package handlers

import (
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/logger"
	"github.com/onnasoft/atlas/internal/search"
)

const (
	adminSearchPageSize = 20
	msgAdminSearchError = "Storage did not respond to the search."
)

// AdminSearchHandler es la pantalla de búsqueda del admin: prueba la búsqueda de texto sobre el contenido indexado.
type AdminSearchHandler struct {
	Searcher Searcher // nil si el almacenamiento no está configurado
}

type adminSearchPage struct {
	pageData
	Notice string
	Query  string
}

type adminSearchRow struct {
	DocumentID string
	URL        string
	Title      string
	Heading    string
	Language   string
	Snippet    template.HTML
	Score      float64
}

type adminSearchResults struct {
	Query    string
	Notice   string
	Warn     bool
	Searched bool
	Items    []adminSearchRow
	Total    int
	Page     int
	Pages    int
	PrevURL  string
	NextURL  string
}

// Page muestra la pantalla de búsqueda. Los resultados se cargan con htmx en la misma página.
func (h *AdminSearchHandler) Page(c *gin.Context) {
	_, sess, _ := currentSession(c)
	data := adminSearchPage{
		pageData: pageData{
			Title: "Search", CSRFToken: sess.CSRFToken, Username: sess.Username,
			Initial: initial(sess.Username), Active: "search",
		},
		Query: strings.TrimSpace(c.Query("q")),
	}
	if h.Searcher == nil {
		data.Notice = msgSearchDisabled
	}
	renderHTML(c, http.StatusOK, "search", data)
}

// Results devuelve los resultados de una consulta como fragmento de htmx.
func (h *AdminSearchHandler) Results(c *gin.Context) {
	if h.Searcher == nil {
		renderPartialHTML(c, "search", "search_results", adminSearchResults{Notice: msgSearchDisabled, Warn: true})
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		renderPartialHTML(c, "search", "search_results", adminSearchResults{})
		return
	}
	if len(q) > maxQueryLength {
		renderPartialHTML(c, "search", "search_results", adminSearchResults{Query: q, Notice: "The query is too long.", Warn: true})
		return
	}
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 || page > maxOffset/adminSearchPageSize {
		page = 1
	}

	out, err := h.Searcher.LexicalSearch(c.Request.Context(), search.Query{
		Text: q, Limit: adminSearchPageSize, Offset: (page - 1) * adminSearchPageSize,
	})
	if err != nil {
		logger.Default.With("error", err.Error()).Error("falló la búsqueda del admin")
		renderPartialHTML(c, "search", "search_results", adminSearchResults{Query: q, Notice: msgAdminSearchError, Warn: true})
		return
	}

	rows := make([]adminSearchRow, 0, len(out.Hits))
	for _, hit := range out.Hits {
		rows = append(rows, adminSearchRow{
			DocumentID: hit.DocumentID, URL: hit.URL, Title: hit.Title, Heading: hit.Heading,
			Language: hit.Language, Snippet: resaltar(hit.Snippet), Score: hit.Score,
		})
	}
	pages := (out.Total + adminSearchPageSize - 1) / adminSearchPageSize
	res := adminSearchResults{
		Query: q, Searched: true, Items: rows, Total: out.Total, Page: page, Pages: pages,
	}
	if page > 1 {
		res.PrevURL = adminSearchURL(q, page-1)
	}
	if page < pages {
		res.NextURL = adminSearchURL(q, page+1)
	}
	renderPartialHTML(c, "search", "search_results", res)
}

func adminSearchURL(q string, page int) string {
	v := url.Values{}
	v.Set("q", q)
	v.Set("page", strconv.Itoa(page))
	return "/admin/search-results?" + v.Encode()
}
