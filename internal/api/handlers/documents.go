package handlers

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/logger"
	"github.com/onnasoft/atlas/internal/storage"
)

// DocumentIndex is Atlas's document index (PostgreSQL). nil if there is no database.
type DocumentIndex interface {
	List(ctx context.Context, f document.ListFilter, limit, offset int) ([]document.Summary, int, error)
	Languages(ctx context.Context) ([]string, error)
	Counts(ctx context.Context) (originals, duplicates int, err error)
	Get(ctx context.Context, id string) (document.Summary, error)
}

// DocumentReader reads the content of a document from storage. nil if it is not configured.
type DocumentReader interface {
	GetDocument(ctx context.Context, id string) (storage.Document, error)
}

const (
	documentsPageSize   = 50
	documentPreviewSize = 4000 // characters of the content shown on the record
	msgDocumentsNoDB    = "Documents are not available: configure database.url in atlas.yaml."
	msgDocumentsNoStore = "Document content is not available: configure storage in atlas.yaml."
	msgDocumentNotFound = "That document does not exist."
)

var documentIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// DocumentsHandler serves the documents screen: list, search and the record of each one.
type DocumentsHandler struct {
	Index  DocumentIndex  // nil if there is no database
	Reader DocumentReader // nil if there is no storage
}

type documentsPage struct {
	pageData
	Notice    string
	Query     string
	Language  string
	Languages []string
}

type documentRows struct {
	Items          []document.Summary
	Total          int
	Page           int
	Pages          int
	Query          string
	Language       string
	Languages      []string
	ShowDuplicates bool
	Originals      int
	Duplicates     int
	PrevURL        string
	NextURL        string
	ToggleURL      string
}

type documentDetail struct {
	pageData
	Summary document.Summary
	Content string
	// Rendered is Content as HTML, from its markdown.
	Rendered  template.HTML
	Truncated bool
	Metadata  string
	CreatedAt time.Time
	Storage   bool
	Notice    string
	Found     bool
}

// Page shows the list of documents. Search and pagination go in the URL.
func (h *DocumentsHandler) Page(c *gin.Context) {
	_, sess, _ := currentSession(c)
	data := documentsPage{
		pageData: pageData{
			Title: "Documents", CSRFToken: sess.CSRFToken, Username: sess.Username,
			Initial: initial(sess.Username), Active: "documents",
		},
		Query: strings.TrimSpace(c.Query("q")),
	}
	if h.Index == nil {
		data.Notice = msgDocumentsNoDB
	} else {
		data.Language = document.NormalizeLanguage(c.Query("language"))
		langs, err := h.Index.Languages(c.Request.Context())
		if err != nil {
			logger.Default.With("error", err.Error()).Error("could not read the document languages")
		}
		data.Languages = langs
	}
	renderHTML(c, http.StatusOK, "documents", data)
}

// List shows a page of documents.
func (h *DocumentsHandler) List(c *gin.Context) {
	if h.Index == nil {
		renderPartialHTML(c, "documents", "documents_notice", crawlerNotice{Message: msgDocumentsNoDB, Warn: true})
		return
	}
	ctx := c.Request.Context()
	q := strings.TrimSpace(c.Query("q"))
	lang := document.NormalizeLanguage(c.Query("language"))
	showDup := c.Query("duplicates") == "1"
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 {
		page = 1
	}
	filter := document.ListFilter{Query: q, Language: lang, IncludeDuplicates: showDup}
	items, total, err := h.Index.List(ctx, filter, documentsPageSize, (page-1)*documentsPageSize)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not list the documents")
		renderPartialHTML(c, "documents", "documents_notice", crawlerNotice{Message: "Could not read documents.", Warn: true})
		return
	}
	originals, duplicates, err := h.Index.Counts(ctx)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not count the documents")
		renderPartialHTML(c, "documents", "documents_notice", crawlerNotice{Message: "Could not read documents.", Warn: true})
		return
	}
	langs, err := h.Index.Languages(ctx)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not read the document languages")
	}
	pages := (total + documentsPageSize - 1) / documentsPageSize
	rows := documentRows{
		Items: items, Total: total, Page: page, Pages: pages, Query: q, Language: lang, Languages: langs,
		ShowDuplicates: showDup, Originals: originals, Duplicates: duplicates,
		ToggleURL: listURL(document.ListFilter{Query: q, Language: lang, IncludeDuplicates: !showDup}, 1),
	}
	if page > 1 {
		rows.PrevURL = listURL(filter, page-1)
	}
	if page < pages {
		rows.NextURL = listURL(filter, page+1)
	}
	renderPartialHTML(c, "documents", "documents_list", rows)
}

// Detail shows the record of a document: index data and storage content.
func (h *DocumentsHandler) Detail(c *gin.Context) {
	_, sess, _ := currentSession(c)
	data := documentDetail{pageData: pageData{
		Title: "Document", CSRFToken: sess.CSRFToken, Username: sess.Username,
		Initial: initial(sess.Username), Active: "documents",
	}}
	id := c.Param("id")
	if !documentIDPattern.MatchString(id) || h.Index == nil {
		if h.Index == nil {
			data.Notice = msgDocumentsNoDB
		} else {
			data.Notice = msgDocumentNotFound
		}
		renderHTML(c, http.StatusNotFound, "document", data)
		return
	}
	ctx := c.Request.Context()
	sum, err := h.Index.Get(ctx, id)
	if errors.Is(err, document.ErrNotFound) {
		data.Notice = msgDocumentNotFound
		renderHTML(c, http.StatusNotFound, "document", data)
		return
	}
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not read the document")
		data.Notice = "Could not read the document."
		renderHTML(c, http.StatusInternalServerError, "document", data)
		return
	}
	data.Found = true
	data.Summary = sum
	if h.Reader == nil {
		data.Notice = msgDocumentsNoStore
		renderHTML(c, http.StatusOK, "document", data)
		return
	}
	stored, err := h.Reader.GetDocument(ctx, id)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		data.Notice = "The content is not in storage yet."
	case err != nil:
		logger.Default.With("error", err.Error()).Error("could not read the document content")
		data.Notice = "Could not read the content from storage."
	default:
		data.Storage = true
		data.CreatedAt = stored.CreatedAt
		content := stored.Content
		if len([]rune(content)) > documentPreviewSize {
			content = string([]rune(content)[:documentPreviewSize])
			data.Truncated = true
		}
		data.Content = content
		data.Rendered = markdownHTML(content)
		data.Metadata = formatMetadata(stored.Metadata)
	}
	renderHTML(c, http.StatusOK, "document", data)
}

func listURL(f document.ListFilter, page int) string {
	v := url.Values{}
	if f.Query != "" {
		v.Set("q", f.Query)
	}
	if f.Language != "" {
		v.Set("language", f.Language)
	}
	if f.IncludeDuplicates {
		v.Set("duplicates", "1")
	}
	v.Set("page", strconv.Itoa(page))
	return "/admin/documents-list?" + v.Encode()
}

// formatMetadata shows the metadata as key: value pairs, sorted by key.
func formatMetadata(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortStrings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s: %v", k, m[k])
	}
	return b.String()
}

func sortStrings(s []string) { sort.Strings(s) }
