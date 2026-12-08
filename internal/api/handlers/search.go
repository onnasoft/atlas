package handlers

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/logger"
	"github.com/onnasoft/atlas/internal/search"
	"github.com/onnasoft/atlas/internal/storage"
)

// Searcher es lo que la API de búsqueda necesita del almacenamiento. *storage.Client lo cumple.
type Searcher interface {
	LexicalSearch(ctx context.Context, q search.Query) (search.Page, error)
	HybridSearch(ctx context.Context, q search.Query) (search.Page, error)
}

const (
	msgSearchDisabled = "Search is not available: configure storage in atlas.yaml."
	maxQueryLength    = 500
	maxURLPrefix      = 2048
	maxOffset         = 10_000
)

// SearchHandler atiende la búsqueda de texto sobre el contenido indexado.
type SearchHandler struct {
	Searcher Searcher // nil si el almacenamiento no está configurado
}

// Lexical busca en el texto de los documentos.
//
//	GET /api/v1/search?q=...&limit=10&offset=0&source=html&url_prefix=https://docs.example.com/&language=es
//
// Las frases van entre comillas: q="caché del navegador".
func (h *SearchHandler) Lexical(c *gin.Context) {
	if h.Searcher == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": msgSearchDisabled})
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	if q == "" || len(q) > maxQueryLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": "q is required and must be at most 500 characters."})
		return
	}
	limit, ok := intParam(c, "limit", 10, 1, 50)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be an integer between 1 and 50."})
		return
	}
	offset, ok := intParam(c, "offset", 0, 0, maxOffset)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "offset must be an integer between 0 and 10000."})
		return
	}
	source := c.Query("source")
	if source != "" && source != "html" && source != "markdown" {
		c.JSON(http.StatusBadRequest, gin.H{"error": `source must be "html" or "markdown".`})
		return
	}
	prefix := c.Query("url_prefix")
	if prefix != "" && (len(prefix) > maxURLPrefix || !(strings.HasPrefix(prefix, "http://") || strings.HasPrefix(prefix, "https://"))) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "url_prefix must be an http or https URL."})
		return
	}

	language := ""
	if raw := c.Query("language"); raw != "" {
		language = document.NormalizeLanguage(raw)
		if language == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": `language must be a language code such as "es" or "en-US".`})
			return
		}
	}

	page, err := h.Searcher.LexicalSearch(c.Request.Context(), search.Query{
		Text: q, Limit: limit, Offset: offset, Source: source, URLPrefix: prefix, Language: language,
	})
	if err != nil {
		var apiErr *storage.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusBadRequest {
			c.JSON(http.StatusBadRequest, gin.H{"error": apiErr.Message})
			return
		}
		logger.Default.With("error", err.Error()).Error("falló la búsqueda en el almacenamiento")
		c.JSON(http.StatusBadGateway, gin.H{"error": "Storage did not respond to the search."})
		return
	}
	if page.Hits == nil {
		page.Hits = []search.Hit{}
	}
	c.JSON(http.StatusOK, gin.H{
		"query":   q,
		"results": page.Hits,
		"total":   page.Total,
		"limit":   limit,
		"offset":  offset,
	})
}

// intParam lee un parámetro entero con valor por defecto. ok es false si el valor no es válido.
func intParam(c *gin.Context, name string, def, min, max int) (int, bool) {
	raw := c.Query(name)
	if raw == "" {
		return def, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return 0, false
	}
	return n, true
}
