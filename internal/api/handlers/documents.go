package handlers

import (
	"context"
	"errors"
	"fmt"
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

// DocumentIndex es el índice de documentos de Atlas (PostgreSQL). nil si no hay base de datos.
type DocumentIndex interface {
	List(ctx context.Context, q string, includeDuplicates bool, limit, offset int) ([]document.Summary, int, error)
	Counts(ctx context.Context) (originals, duplicates int, err error)
	Get(ctx context.Context, id string) (document.Summary, error)
}

// DocumentReader lee el contenido de un documento desde el almacenamiento. nil si no está configurado.
type DocumentReader interface {
	GetDocument(ctx context.Context, id string) (storage.Document, error)
}

const (
	documentsPageSize   = 50
	documentPreviewSize = 4000 // caracteres del contenido que se muestran en la ficha
	msgDocumentsNoDB    = "Documents are not available: configure database.url in atlas.yaml."
	msgDocumentsNoStore = "Document content is not available: configure storage in atlas.yaml."
	msgDocumentNotFound = "That document does not exist."
)

var documentIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// DocumentsHandler atiende la pantalla de documentos: lista, búsqueda y ficha de cada uno.
type DocumentsHandler struct {
	Index  DocumentIndex  // nil si no hay base de datos
	Reader DocumentReader // nil si no hay almacenamiento
}

type documentsPage struct {
	pageData
	Notice string
	Query  string
}

type documentRows struct {
	Items          []document.Summary
	Total          int
	Page           int
	Pages          int
	Query          string
	ShowDuplicates bool
	Originals      int
	Duplicates     int
	PrevURL        string
	NextURL        string
	ToggleURL      string
}

type documentDetail struct {
	pageData
	Summary   document.Summary
	Content   string
	Truncated bool
	Metadata  string
	CreatedAt time.Time
	Storage   bool
	Notice    string
	Found     bool
}

// Page muestra la lista de documentos. La búsqueda y la paginación van en la URL.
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
	}
	renderHTML(c, http.StatusOK, "documents", data)
}

// List muestra una página de documentos.
func (h *DocumentsHandler) List(c *gin.Context) {
	if h.Index == nil {
		renderPartialHTML(c, "documents", "documents_notice", crawlerNotice{Message: msgDocumentsNoDB, Warn: true})
		return
	}
	ctx := c.Request.Context()
	q := strings.TrimSpace(c.Query("q"))
	showDup := c.Query("duplicates") == "1"
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 {
		page = 1
	}
	items, total, err := h.Index.List(ctx, q, showDup, documentsPageSize, (page-1)*documentsPageSize)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("no se pudieron listar los documentos")
		renderPartialHTML(c, "documents", "documents_notice", crawlerNotice{Message: "Could not read documents.", Warn: true})
		return
	}
	originals, duplicates, err := h.Index.Counts(ctx)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("no se pudieron contar los documentos")
		renderPartialHTML(c, "documents", "documents_notice", crawlerNotice{Message: "Could not read documents.", Warn: true})
		return
	}
	pages := (total + documentsPageSize - 1) / documentsPageSize
	rows := documentRows{
		Items: items, Total: total, Page: page, Pages: pages, Query: q, ShowDuplicates: showDup,
		Originals: originals, Duplicates: duplicates, ToggleURL: listURL(q, 1, !showDup),
	}
	if page > 1 {
		rows.PrevURL = listURL(q, page-1, showDup)
	}
	if page < pages {
		rows.NextURL = listURL(q, page+1, showDup)
	}
	renderPartialHTML(c, "documents", "documents_list", rows)
}

// Detail muestra la ficha de un documento: datos del índice y contenido del almacenamiento.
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
		logger.Default.With("error", err.Error()).Error("no se pudo leer el documento")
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
		logger.Default.With("error", err.Error()).Error("no se pudo leer el contenido del documento")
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
		data.Metadata = formatMetadata(stored.Metadata)
	}
	renderHTML(c, http.StatusOK, "document", data)
}

func listURL(q string, page int, showDup bool) string {
	v := url.Values{}
	if q != "" {
		v.Set("q", q)
	}
	if showDup {
		v.Set("duplicates", "1")
	}
	v.Set("page", strconv.Itoa(page))
	return "/admin/documents-list?" + v.Encode()
}

// formatMetadata muestra los metadatos como pares clave: valor, ordenados por clave.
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
