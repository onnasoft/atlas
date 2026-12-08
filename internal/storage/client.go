// Package storage es el cliente HTTP del servicio atlas-storage (Cloudflare Workers: D1 + Vectorize).
package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/search"
)

// ErrNotFound indica que el documento no existe en el servicio.
var ErrNotFound = errors.New("documento no encontrado")

// Document es un documento completo guardado en el servicio.
type Document struct {
	ID        string         `json:"id"`
	URL       string         `json:"url"`
	Title     string         `json:"title"`
	Content   string         `json:"content"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// DocumentInput es lo que se envía para crear o actualizar un documento. La identidad es la URL.
// Chunks, si no es nil, reemplaza los fragmentos guardados; nil los deja como están.
type DocumentInput struct {
	URL         string         `json:"url"`
	Title       string         `json:"title,omitempty"`
	Content     string         `json:"content"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	Version     int            `json:"version,omitempty"`
	ContentHash string         `json:"content_hash,omitempty"`
	DuplicateOf string         `json:"duplicate_of,omitempty"`
	Language    string         `json:"language,omitempty"` // subetiqueta principal: "es", "en"
	Chunks      []ChunkInput   `json:"chunks"`
}

// ChunkInput es un fragmento de un documento. El ID lo calcula Atlas y es estable.
type ChunkInput struct {
	ID      string `json:"id"`
	Ordinal int    `json:"ordinal"`
	Heading string `json:"heading,omitempty"`
	Text    string `json:"text"`
	Hash    string `json:"hash"`
}

// Provider es el contrato que cumple cualquier almacenamiento de Atlas: indexar, recuperar, borrar y buscar.
// Atlas no depende de Cloudflare fuera de este paquete; otra implementación cumple la misma interfaz.
// El almacenamiento genera sus propios vectores con su modelo; Atlas no conoce el modelo.
type Provider interface {
	PutDocument(ctx context.Context, in DocumentInput) (PutResult, error)
	GetDocument(ctx context.Context, id string) (Document, error)
	DeleteDocument(ctx context.Context, id string) error
	// Search busca por similitud semántica: el almacenamiento vectoriza la consulta.
	Search(ctx context.Context, query string, limit int) ([]search.Hit, error)
	// LexicalSearch busca por texto con ranking BM25, frases y filtros.
	LexicalSearch(ctx context.Context, q search.Query) (search.Page, error)
}

// PutResult es la respuesta a PutDocument.
type PutResult struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Client habla con el servicio atlas-storage. Es seguro para uso concurrente.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// APIError es un error devuelto por el servicio con su código HTTP.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("atlas-storage respondió %d: %s", e.Status, e.Message)
}

// New crea un cliente para baseURL (por ejemplo https://atlas-storage.example.workers.dev) con el token Bearer.
func New(baseURL, token string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

// Health comprueba que el servicio responde.
func (c *Client) Health(ctx context.Context) error {
	var out struct {
		Status string `json:"status"`
	}
	if err := c.do(ctx, http.MethodGet, "/health", nil, &out); err != nil {
		return err
	}
	if out.Status != "ok" {
		return fmt.Errorf("estado inesperado del servicio: %q", out.Status)
	}
	return nil
}

// PutDocument crea o actualiza el documento de in.URL.
func (c *Client) PutDocument(ctx context.Context, in DocumentInput) (PutResult, error) {
	var out PutResult
	err := c.do(ctx, http.MethodPut, "/v1/documents", in, &out)
	return out, err
}

// GetDocument devuelve el documento con ese id, o ErrNotFound.
func (c *Client) GetDocument(ctx context.Context, id string) (Document, error) {
	var out Document
	err := c.do(ctx, http.MethodGet, "/v1/documents/"+id, nil, &out)
	return out, err
}

// DeleteDocument borra el documento con ese id, o devuelve ErrNotFound.
func (c *Client) DeleteDocument(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/documents/"+id, nil, nil)
}

// Search busca los documentos más parecidos a la consulta. limit va de 1 a 50.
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

// LexicalSearch consulta el índice de texto del servicio. Los filtros vacíos no se envían.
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

// HybridSearch combina la búsqueda de texto con la semántica (RRF). El servicio devuelve solo los
// primeros q.Limit resultados, sin paginación ni total: Offset no se envía.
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
	var out struct {
		Results []search.Hit `json:"results"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/search/hybrid", body, &out); err != nil {
		return search.Page{}, err
	}
	return search.Page{Hits: out.Results, Total: len(out.Results), Limit: q.Limit}, nil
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
		return fmt.Errorf("conectando con atlas-storage: %w", err)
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

// Put guarda un documento extraído en atlas-storage, con sus fragmentos. Implementa document.Sink.
// La identidad del documento en el servicio es su URL canónica, igual que document.ID en Atlas.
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
		Chunks:      chunks, // siempre presente: una lista vacía borra los fragmentos anteriores
	})
	return err
}

// Delete borra el documento con ese id. Implementa document.Sink. Un documento que ya no existe
// no es un error: el resultado final es el mismo.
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
