package handlers

import (
	"context"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/logger"
	"github.com/onnasoft/atlas/internal/search"
)

const (
	adminSearchPageSize = 20
	adminSearchLexical  = "lexical"
	adminSearchHybrid   = "hybrid"
	msgAdminSearchError = "Storage did not respond to the search."
)

// AdminSearchHandler is the admin search screen: it tests search over the indexed content.
type AdminSearchHandler struct {
	Searcher  Searcher       // nil if the storage is not configured
	Languages LanguageLister // nil if there is no database; without it the selector only shows "all"
}

// LanguageLister lists the languages of the indexed documents. *store.Documents fulfills it.
type LanguageLister interface {
	Languages(ctx context.Context) ([]string, error)
}

type adminSearchPage struct {
	pageData
	Notice    string
	Query     string
	Mode      string
	Language  string
	Languages []string
}

type adminSearchRow struct {
	DocumentID string
	URL        string
	Title      string
	Heading    string
	Language   string
	Snippet    template.HTML
	Score      float64
	// MoreSections counts the other sections of the same document that also matched.
	MoreSections int
}

type adminSearchResults struct {
	Query    string
	Mode     string
	Language string
	Notice   string
	Warn     bool
	Searched bool
	Hybrid   bool
	Items    []adminSearchRow
	Total    int
	Page     int
	Pages    int
	PrevURL  string
	NextURL  string
}

// Page shows the search screen. The results load with htmx on the same page.
func (h *AdminSearchHandler) Page(c *gin.Context) {
	_, sess, _ := currentSession(c)
	data := adminSearchPage{
		pageData: pageData{
			Title: "Search", CSRFToken: sess.CSRFToken, Username: sess.Username,
			Initial: initial(sess.Username), Active: "search",
		},
		Query:    strings.TrimSpace(c.Query("q")),
		Mode:     adminSearchMode(c.Query("mode")),
		Language: document.NormalizeLanguage(c.Query("language")),
	}
	if h.Searcher == nil {
		data.Notice = msgSearchDisabled
	}
	if h.Languages != nil {
		langs, err := h.Languages.Languages(c.Request.Context())
		if err != nil {
			logger.Default.With("error", err.Error()).Error("could not read the languages for the search")
		}
		data.Languages = langs
	}
	renderHTML(c, http.StatusOK, "search", data)
}

// Results returns the results of a query as an htmx fragment.
func (h *AdminSearchHandler) Results(c *gin.Context) {
	if h.Searcher == nil {
		renderPartialHTML(c, "search", "search_results", adminSearchResults{Notice: msgSearchDisabled, Warn: true})
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	mode := adminSearchMode(c.Query("mode"))
	lang := document.NormalizeLanguage(c.Query("language"))
	if q == "" {
		renderPartialHTML(c, "search", "search_results", adminSearchResults{Mode: mode, Language: lang})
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

	base := adminSearchResults{Query: q, Mode: mode, Language: lang, Searched: true, Hybrid: mode == adminSearchHybrid}
	ctx := c.Request.Context()
	var out search.Page
	if mode == adminSearchHybrid {
		// Hybrid mode does not paginate: it returns the first results.
		out, err = h.Searcher.HybridSearch(ctx, search.Query{Text: q, Limit: adminSearchPageSize, Language: lang})
		page = 1
	} else {
		out, err = h.Searcher.LexicalSearch(ctx, search.Query{
			Text: q, Limit: adminSearchPageSize, Offset: (page - 1) * adminSearchPageSize, Language: lang,
		})
	}
	if err != nil {
		logger.Default.With("error", err.Error()).Error("admin search failed")
		base.Notice, base.Warn, base.Searched = msgAdminSearchError, true, false
		renderPartialHTML(c, "search", "search_results", base)
		return
	}

	// One row per document: the best section is shown, and the others are counted.
	rows := make([]adminSearchRow, 0, len(out.Hits))
	rowOf := map[string]int{}
	for _, hit := range out.Hits {
		if i, seen := rowOf[hit.DocumentID]; seen && hit.DocumentID != "" {
			rows[i].MoreSections++
			continue
		}
		rowOf[hit.DocumentID] = len(rows)
		rows = append(rows, adminSearchRow{
			DocumentID: hit.DocumentID, URL: hit.URL, Title: hit.Title, Heading: hit.Heading,
			Language: hit.Language, Snippet: highlight(hit.Snippet), Score: hit.Score,
		})
	}
	pages := (out.Total + adminSearchPageSize - 1) / adminSearchPageSize
	base.Items, base.Total, base.Page, base.Pages = rows, out.Total, page, pages
	if page > 1 {
		base.PrevURL = adminSearchURL(q, mode, lang, page-1)
	}
	if page < pages {
		base.NextURL = adminSearchURL(q, mode, lang, page+1)
	}
	renderPartialHTML(c, "search", "search_results", base)
}

// adminSearchMode accepts "lexical" or "hybrid"; any other value uses lexical.
func adminSearchMode(raw string) string {
	if raw == adminSearchHybrid {
		return adminSearchHybrid
	}
	return adminSearchLexical
}

func adminSearchURL(q, mode, lang string, page int) string {
	v := url.Values{}
	v.Set("q", q)
	v.Set("mode", mode)
	if lang != "" {
		v.Set("language", lang)
	}
	v.Set("page", strconv.Itoa(page))
	return "/admin/search-results?" + v.Encode()
}
