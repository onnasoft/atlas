// Package storage is the HTTP client of the atlas-storage service (Cloudflare Workers: D1 + Vectorize).
package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/search"
)

// ErrNotFound reports that the document does not exist in the service.
var ErrNotFound = errors.New("document not found")

// Document is a complete document stored in the service.
type Document struct {
	ID        string         `json:"id"`
	URL       string         `json:"url"`
	Title     string         `json:"title"`
	Content   string         `json:"content"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// DocumentInput is what is sent to create or update a document. Its identity is the URL.
// Chunks, if not nil, replaces the stored chunks; nil leaves them as they are.
type DocumentInput struct {
	URL         string         `json:"url"`
	Title       string         `json:"title,omitempty"`
	Content     string         `json:"content"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	Version     int            `json:"version,omitempty"`
	ContentHash string         `json:"content_hash,omitempty"`
	DuplicateOf string         `json:"duplicate_of,omitempty"`
	Language    string         `json:"language,omitempty"` // primary subtag: "es", "en"
	Chunks      []ChunkInput   `json:"chunks"`
}

// ChunkInput is a chunk of a document. Atlas computes the ID and it is stable.
type ChunkInput struct {
	ID      string `json:"id"`
	Ordinal int    `json:"ordinal"`
	Heading string `json:"heading,omitempty"`
	Text    string `json:"text"`
	Hash    string `json:"hash"`
}

// Provider is the contract every Atlas storage fulfills: index, retrieve, delete and search.
// Atlas does not depend on Cloudflare outside this package; another implementation fulfills the same interface.
// The storage generates its own vectors with its model; Atlas does not know the model.
//
// Invariants, verified by internal/contract.StorageProvider (search is not covered by that suite):
//   - The ID of a document is a function of its URL: putting the same URL again returns the same ID.
//   - GetDocument returns the content of the last successful put.
//   - GetDocument and DeleteDocument of an unknown ID return ErrNotFound.
//   - After DeleteDocument, GetDocument of that ID returns ErrNotFound.
type Provider interface {
	PutDocument(ctx context.Context, in DocumentInput) (PutResult, error)
	GetDocument(ctx context.Context, id string) (Document, error)
	DeleteDocument(ctx context.Context, id string) error
	// Search looks up by semantic similarity: the storage vectorizes the query.
	Search(ctx context.Context, query string, limit int) ([]search.Hit, error)
	// LexicalSearch looks up by text with BM25 ranking, phrases and filters.
	LexicalSearch(ctx context.Context, q search.Query) (search.Page, error)
}

// PutResult is the response to PutDocument.
type PutResult struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Client talks to the atlas-storage service. It is safe for concurrent use.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// APIError is an error returned by the service with its HTTP code.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("atlas-storage responded %d: %s", e.Status, e.Message)
}

// New creates a client for baseURL (for example https://atlas-storage.example.workers.dev) with the Bearer token.
func New(baseURL, token string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

// Health checks that the service responds.
func (c *Client) Health(ctx context.Context) error {
	var out struct {
		Status string `json:"status"`
	}
	if err := c.do(ctx, http.MethodGet, "/health", nil, &out); err != nil {
		return err
	}
	if out.Status != "ok" {
		return fmt.Errorf("unexpected service status: %q", out.Status)
	}
	return nil
}

// PutDocument creates or updates the document for in.URL.
func (c *Client) PutDocument(ctx context.Context, in DocumentInput) (PutResult, error) {
	var out PutResult
	err := c.do(ctx, http.MethodPut, "/v1/documents", in, &out)
	return out, err
}

// GetDocument returns the document with that id, or ErrNotFound.
func (c *Client) GetDocument(ctx context.Context, id string) (Document, error) {
	var out Document
	err := c.do(ctx, http.MethodGet, "/v1/documents/"+id, nil, &out)
	return out, err
}

// DeleteDocument deletes the document with that id, or returns ErrNotFound.
func (c *Client) DeleteDocument(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/documents/"+id, nil, nil)
}

// Search finds the documents most similar to the query. limit goes from 1 to 50.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]search.Hit, error) {
	var out struct {
		Results []struct {
			ID      string  `json:"id"`
			URL     string  `json:"url"`
			Title   string  `json:"title"`
			Snippet string  `json:"snippet"`
			Score   float64 `json:"score"`
		} `json:"results"`
	}
	body := map[string]any{"query": query, "limit": limit}
	if err := c.do(ctx, http.MethodPost, "/v1/search", body, &out); err != nil {
		return nil, err
	}
	hits := make([]search.Hit, 0, len(out.Results))
	for _, r := range out.Results {
		hits = append(hits, search.Hit{DocumentID: r.ID, URL: r.URL, Title: r.Title, Snippet: r.Snippet, Score: r.Score})
	}
	return hits, nil
}

// Rerank scores each text against the query with a reranker model. ids and texts are parallel slices. The
// returned map goes from id to a score in (0, 1), where a higher score is a better match.
func (c *Client) Rerank(ctx context.Context, query string, ids, texts []string) (map[string]float64, error) {
	if len(ids) != len(texts) {
		return nil, fmt.Errorf("rerank: %d ids for %d texts", len(ids), len(texts))
	}
	passages := make([]map[string]string, 0, len(ids))
	for i := range ids {
		passages = append(passages, map[string]string{"id": ids[i], "text": texts[i]})
	}
	var out struct {
		Scores []struct {
			ID    string  `json:"id"`
			Score float64 `json:"score"`
		} `json:"scores"`
	}
	body := map[string]any{"query": query, "passages": passages}
	if err := c.do(ctx, http.MethodPost, "/v1/rerank", body, &out); err != nil {
		return nil, err
	}
	scores := make(map[string]float64, len(out.Scores))
	for _, s := range out.Scores {
		scores[s.ID] = s.Score
	}
	return scores, nil
}

// Chunks returns the text of every section of a document, by section id. A document that does not exist has
// no sections.
func (c *Client) Chunks(ctx context.Context, documentID string) (map[string]string, error) {
	var out struct {
		Chunks []struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"chunks"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/documents/"+url.PathEscape(documentID)+"/chunks", nil, &out); err != nil {
		if errors.Is(err, ErrNotFound) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	texts := make(map[string]string, len(out.Chunks))
	for _, ch := range out.Chunks {
		texts[ch.ID] = ch.Text
	}
	return texts, nil
}

// LexicalSearch queries the service's text index. Empty filters are not sent.
func (c *Client) LexicalSearch(ctx context.Context, q search.Query) (search.Page, error) {
	body := map[string]any{"query": q.Text, "limit": q.Limit, "offset": q.Offset}
	if q.Source != "" {
		body["source"] = q.Source
	}
	if q.URLPrefix != "" {
		body["url_prefix"] = q.URLPrefix
	}
	if q.Language != "" {
		body["language"] = q.Language
	}
	var out search.Page
	if err := c.do(ctx, http.MethodPost, "/v1/search/lexical", body, &out); err != nil {
		return search.Page{}, err
	}
	return out, nil
}

// HybridSearch combines text search with semantic search (RRF). The service returns only the
// first q.Limit results, with no pagination or total: Offset is not sent.
func (c *Client) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	body := map[string]any{"query": q.Text, "limit": q.Limit}
	if q.Source != "" {
		body["source"] = q.Source
	}
	if q.URLPrefix != "" {
		body["url_prefix"] = q.URLPrefix
	}
	if q.Language != "" {
		body["language"] = q.Language
	}
	// The hybrid endpoint names the document "id", not "document_id" as the text search does.
	var out struct {
		Results []struct {
			ID string `json:"id"`
			search.Hit
		} `json:"results"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/search/hybrid", body, &out); err != nil {
		return search.Page{}, err
	}
	hits := make([]search.Hit, 0, len(out.Results))
	for _, r := range out.Results {
		hit := r.Hit
		if hit.DocumentID == "" {
			hit.DocumentID = r.ID
		}
		hits = append(hits, hit)
	}
	return search.Page{Hits: hits, Total: len(hits), Limit: q.Limit}, nil
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if path != "/health" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("connecting to atlas-storage: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode == http.StatusNoContent || out == nil {
		if resp.StatusCode >= 400 {
			return apiError(resp)
		}
		return nil
	}
	if resp.StatusCode >= 400 {
		return apiError(resp)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out)
}

func apiError(resp *http.Response) error {
	var payload struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&payload)
	msg := payload.Error
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return &APIError{Status: resp.StatusCode, Message: msg}
}

// Put stores an extracted document in atlas-storage, with its chunks. It implements document.Sink.
// The document's identity in the service is its canonical URL, the same as document.ID in Atlas.
func (c *Client) Put(ctx context.Context, doc document.Document) error {
	meta := map[string]any{
		"source": doc.Source,
	}
	if doc.Description != "" {
		meta["description"] = doc.Description
	}
	chunks := make([]ChunkInput, 0, len(doc.Chunks))
	for _, ch := range doc.Chunks {
		chunks = append(chunks, ChunkInput{ID: ch.ID, Ordinal: ch.Ordinal, Heading: ch.Heading, Text: ch.Text, Hash: ch.Hash})
	}
	_, err := c.PutDocument(ctx, DocumentInput{
		URL:         doc.CanonicalURL,
		Title:       doc.Title,
		Content:     doc.Content,
		Metadata:    meta,
		Language:    doc.Language,
		Version:     doc.Version,
		ContentHash: doc.ContentHash,
		DuplicateOf: doc.DuplicateOf,
		Chunks:      chunks, // always present: an empty list deletes the previous chunks
	})
	return err
}

// Delete deletes the document with that id. It implements document.Sink. A document that no longer exists
// is not an error: the final result is the same.
func (c *Client) Delete(ctx context.Context, id string) error {
	err := c.DeleteDocument(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

var (
	_ document.Sink = (*Client)(nil)
	_ Provider      = (*Client)(nil)
)
