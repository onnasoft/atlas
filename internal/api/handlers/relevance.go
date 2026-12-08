package handlers

import (
	"context"
	"html"
	"html/template"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/web"
	"github.com/onnasoft/atlas/internal/assistant"
	"github.com/onnasoft/atlas/internal/logger"
	"github.com/onnasoft/atlas/internal/relevance"
	"github.com/onnasoft/atlas/internal/search"
)

// relevanceK is the depth used to evaluate queries: nDCG@10, MRR and recall@10.
const relevanceK = 10

const (
	msgRelevanceNoSearch    = "Search is not available: set storage.url and storage.token in atlas.yaml."
	msgRelevanceNoDB        = "Judgments are stored in PostgreSQL: set database.url in atlas.yaml."
	msgSuggestNotConfigured = "The assistant is not configured: set the assistant section in atlas.yaml."
)

// RelevanceHandler serves the relevance judging page and its report.
type RelevanceHandler struct {
	Searcher   relevance.Searcher // nil if the storage is not configured
	Store      relevance.Store    // nil if there is no database
	Candidates CandidateReviewer  // nil if there is no database
	// SuggestQueries runs the assistant and saves its proposed queries. nil if it is not configured.
	SuggestQueries func(ctx context.Context) (assistant.Result, error)
	// Grades suggests grades for a query's results. nil if it is not configured.
	Grades GradeSuggester
}

// GradeSuggester suggests grades for a query and reads them back. A suggestion is never a judgment.
type GradeSuggester interface {
	SuggestGrades(ctx context.Context, query string) (assistant.GradeSummary, error)
	Suggestions(ctx context.Context, query string) (map[string]assistant.Suggestion, error)
}

// CandidateReviewer lists the candidate queries proposed by the assistant and changes their status.
type CandidateReviewer interface {
	List(ctx context.Context) ([]assistant.Stored, error)
	SetStatus(ctx context.Context, query, status string) (assistant.Stored, bool, error)
}

// validCandidateStatus lists the statuses a person can set on a candidate query.
var validCandidateStatus = map[string]bool{"candidate": true, "approved": true, "rejected": true}

// relevancePage is the data for the full page.
type relevancePage struct {
	pageData
	Query      string
	Notice     string
	Enabled    bool
	Rows       []judgmentRow
	Candidates []assistant.Stored
	CanSuggest bool
	// CanSuggestGrades enables the button that asks the assistant for grades on this query's results.
	CanSuggestGrades bool
	// QueryExpert is set when the query itself is sensitive: no grades are suggested for it.
	QueryExpert     bool
	QueryExpertTerm string
}

// judgmentRow is a search result with its current grade. Grade is -1 if it is unjudged.
type judgmentRow struct {
	Query      string
	ChunkID    string
	DocumentID string
	URL        string
	Title      string
	Heading    string
	Snippet    template.HTML
	Grade      int
	Buttons    []gradeButton
	// Suggested grade from the assistant, -1 if there is none. It is not a judgment.
	SuggestedGrade  int
	SuggestedReason string
	// ExpertOnly marks a result whose text is sensitive: a person must grade it, with no suggestion.
	ExpertOnly bool
}

// gradeButton is a grade button. Active means it is the current grade.
type gradeButton struct {
	Value     string
	Label     string
	Class     string
	Active    bool
	Suggested bool // the assistant suggests this grade; it is marked, but nothing is saved until clicked
}

// reportPage is the data of the report.
type reportPage struct {
	Notice  string
	Summary relevance.Comparison
	Queries []relevance.QueryResult
}

const (
	buttonClass  = "inline-flex items-center rounded-lg px-3 py-1.5 text-xs font-medium ring-1 transition"
	buttonIdle   = "text-slate-600 ring-slate-300 hover:bg-slate-50"
	buttonActive = "bg-sky-600 text-white ring-sky-600"
)

// Page shows the screen. With q, it runs the search and shows the results to judge.
func (h *RelevanceHandler) Page(c *gin.Context) {
	_, sess, _ := currentSession(c)
	data := relevancePage{
		pageData: pageData{
			Title: "Relevance", CSRFToken: sess.CSRFToken, Username: sess.Username,
			Initial: initial(sess.Username), Active: "relevance",
		},
		Query: strings.TrimSpace(c.Query("q")),
	}

	switch {
	case h.Searcher == nil:
		data.Notice = msgRelevanceNoSearch
	case h.Store == nil:
		data.Notice = msgRelevanceNoDB
	default:
		data.Enabled = true
		data.CanSuggest = h.SuggestQueries != nil
		data.CanSuggestGrades = h.Grades != nil
		data.QueryExpert, data.QueryExpertTerm = assistant.Sensitive(data.Query)
		if h.Candidates != nil {
			cands, err := h.Candidates.List(c.Request.Context())
			if err != nil {
				logger.Default.With("error", err.Error()).Error("could not list candidate queries")
			}
			data.Candidates = cands
		}
		if data.Query != "" && len(data.Query) <= maxQueryLength {
			rows, err := h.results(c.Request.Context(), data.Query)
			if err != nil {
				logger.Default.With("error", err.Error()).Error("search for judging failed")
				data.Notice = "Storage did not respond to the search."
			}
			data.Rows = rows
		}
	}
	renderHTML(c, http.StatusOK, "relevance", data)
}

// Judge stores the grade of a result. It replies only with the form of that row, which replaces the previous one.
func (h *RelevanceHandler) Judge(c *gin.Context) {
	if h.Store == nil {
		c.String(http.StatusServiceUnavailable, msgRelevanceNoDB)
		return
	}
	j := relevance.Judgment{
		Query:      strings.TrimSpace(c.PostForm("query")),
		ChunkID:    strings.TrimSpace(c.PostForm("chunk_id")),
		DocumentID: strings.TrimSpace(c.PostForm("document_id")),
		URL:        strings.TrimSpace(c.PostForm("url")),
	}
	if j.Query == "" || len(j.Query) > maxQueryLength || j.ChunkID == "" || len(j.ChunkID) > 128 ||
		len(j.DocumentID) > 128 || len(j.URL) > maxURLPrefix {
		c.String(http.StatusBadRequest, "Invalid judgment data.")
		return
	}

	grade := c.PostForm("grade")
	var err error
	actual := -1
	switch grade {
	case "0", "1", "2":
		j.Grade, _ = strconv.Atoi(grade)
		actual = j.Grade
		err = h.Store.Set(c.Request.Context(), j)
	case "clear":
		err = h.Store.Clear(c.Request.Context(), j.Query, j.ChunkID)
	default:
		c.String(http.StatusBadRequest, "The grade must be 0, 1, 2 or clear.")
		return
	}
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not save relevance judgment")
		c.String(http.StatusInternalServerError, "Could not save the judgment.")
		return
	}

	fila := judgmentRow{Query: j.Query, ChunkID: j.ChunkID, DocumentID: j.DocumentID, URL: j.URL, Grade: actual}
	fila.Buttons = buttons(actual)
	renderPartialHTML(c, "relevance", "relevance_judge", fila)
}

// Report computes the report over all the judged queries.
func (h *RelevanceHandler) Report(c *gin.Context) {
	if h.Searcher == nil || h.Store == nil {
		renderPartialHTML(c, "relevance", "relevance_report", reportPage{Notice: msgRelevanceNoSearch})
		return
	}
	results, comparison, err := relevance.Report(c.Request.Context(), h.Searcher, h.Store, relevanceK)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not compute the relevance report")
		renderPartialHTML(c, "relevance", "relevance_report", reportPage{Notice: "Could not compute the report. Check that storage is responding."})
		return
	}
	renderPartialHTML(c, "relevance", "relevance_report", reportPage{Summary: comparison, Queries: results})
}

// results gathers the first results of the lexical and of the hybrid search, without repeating chunks,
// and joins each one with the grade it already has. The order is by chunk id, not by score or by mode,
// so that whoever judges does not see where each result comes from.
func (h *RelevanceHandler) results(ctx context.Context, q string) ([]judgmentRow, error) {
	lexico, err := h.Searcher.LexicalSearch(ctx, search.Query{Text: q, Limit: relevanceK})
	if err != nil {
		return nil, err
	}
	hibrido, err := h.Searcher.HybridSearch(ctx, search.Query{Text: q, Limit: relevanceK})
	if err != nil {
		return nil, err
	}
	notas, err := h.Store.ForQuery(ctx, q)
	if err != nil {
		return nil, err
	}
	var sugeridas map[string]assistant.Suggestion
	if h.Grades != nil {
		if sugeridas, err = h.Grades.Suggestions(ctx, q); err != nil {
			return nil, err
		}
	}
	vistos := map[string]bool{}
	var hits []search.Hit
	for _, page := range []search.Page{lexico, hibrido} {
		for _, hit := range page.Hits {
			if vistos[hit.ChunkID] {
				continue
			}
			vistos[hit.ChunkID] = true
			hits = append(hits, hit)
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].ChunkID < hits[j].ChunkID })

	rows := make([]judgmentRow, 0, len(hits))
	for _, hit := range hits {
		grade := -1
		if g, ok := notas[hit.ChunkID]; ok {
			grade = g
		}
		row := judgmentRow{
			Query: q, ChunkID: hit.ChunkID, DocumentID: hit.DocumentID, URL: hit.URL,
			Title: hit.Title, Heading: hit.Heading, Snippet: highlight(hit.Snippet),
			Grade: grade, SuggestedGrade: -1,
		}
		if sug, ok := sugeridas[hit.ChunkID]; ok && grade < 0 {
			row.SuggestedGrade, row.SuggestedReason = sug.Grade, sug.Reason
		}
		if grade < 0 {
			if sensitive, _ := assistant.Sensitive(hit.Title + " " + hit.Snippet); sensitive {
				row.ExpertOnly = true
			}
		}
		row.Buttons = buttonsWith(grade, row.SuggestedGrade)
		rows = append(rows, row)
	}
	return rows, nil
}

// buttons marks the button of the current grade. grade -1 means unjudged.
func buttons(grade int) []gradeButton {
	return buttonsWith(grade, -1)
}

// buttonsWith also marks the grade the assistant suggests, when there is one and nobody has graded yet.
func buttonsWith(grade, suggested int) []gradeButton {
	options := []struct{ value, label string }{
		{"0", "Not relevant"}, {"1", "Relevant"}, {"2", "Highly relevant"}, {"clear", "Unjudged"},
	}
	out := make([]gradeButton, 0, len(options))
	for _, o := range options {
		active := (o.value == "clear" && grade < 0) || o.value == strconv.Itoa(grade)
		class := buttonIdle
		if active {
			class = buttonActive
		}
		isSuggested := grade < 0 && suggested >= 0 && o.value == strconv.Itoa(suggested)
		out = append(out, gradeButton{Value: o.value, Label: o.label, Class: buttonClass + " " + class, Active: active, Suggested: isSuggested})
	}
	return out
}

// highlight escapes the chunk and returns only its <mark> tags. The text of the crawled pages
// is never interpreted as HTML.
func highlight(s string) template.HTML {
	e := html.EscapeString(s)
	e = strings.ReplaceAll(e, "&lt;mark&gt;", "<mark>")
	e = strings.ReplaceAll(e, "&lt;/mark&gt;", "</mark>")
	return template.HTML(e)
}

func renderHTML(c *gin.Context, status int, page string, data any) {
	body, err := web.Render(page, data)
	if err != nil {
		logger.Default.With("page", page, "error", err.Error()).Error("error rendering the page")
		c.String(http.StatusInternalServerError, msgServerError)
		return
	}
	c.Data(status, "text/html; charset=utf-8", body)
}

func renderPartialHTML(c *gin.Context, page, name string, data any) {
	body, err := web.RenderPartial(page, name, data)
	if err != nil {
		logger.Default.With("template", name, "error", err.Error()).Error("error rendering the fragment")
		c.String(http.StatusInternalServerError, msgServerError)
		return
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", body)
}

// Review sets the status of a candidate query (candidate, approved or rejected). It replies with the row
// of that query, which replaces the previous one.
func (h *RelevanceHandler) Review(c *gin.Context) {
	if h.Candidates == nil {
		c.String(http.StatusServiceUnavailable, msgRelevanceNoDB)
		return
	}
	query := strings.TrimSpace(c.PostForm("query"))
	status := c.PostForm("status")
	if query == "" || len(query) > maxQueryLength || !validCandidateStatus[status] {
		c.String(http.StatusBadRequest, "Invalid candidate data.")
		return
	}
	row, found, err := h.Candidates.SetStatus(c.Request.Context(), query, status)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not save candidate status")
		c.String(http.StatusInternalServerError, "Could not save the status.")
		return
	}
	if !found {
		c.String(http.StatusNotFound, "There is no such suggested query.")
		return
	}
	renderPartialHTML(c, "relevance", "relevance_candidate", row)
}

// Suggest runs the assistant: it samples indexed documents, asks the model for queries and saves them as
// candidates. The reply replaces the page so the new list appears; if it fails, the reason is shown instead.
func (h *RelevanceHandler) Suggest(c *gin.Context) {
	if h.SuggestQueries == nil {
		c.String(http.StatusServiceUnavailable, msgSuggestNotConfigured)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	if _, err := h.SuggestQueries(ctx); err != nil {
		logger.Default.With("error", err.Error()).Error("could not generate suggested queries")
		msg := html.EscapeString("Could not generate suggestions: " + err.Error())
		c.Data(http.StatusOK, "text/html; charset=utf-8",
			[]byte(`<p role="alert" class="rounded-lg border border-red-300 bg-red-50 px-3 py-2 text-red-800">`+msg+`</p>`))
		return
	}
	c.Header("HX-Refresh", "true")
	c.Status(http.StatusOK)
}

// SuggestGrades asks the assistant for grades on the results of a query. Its suggestions appear marked on
// the page; nothing is counted until a person grades the result. The reply refreshes the page.
func (h *RelevanceHandler) SuggestGrades(c *gin.Context) {
	if h.Grades == nil {
		c.String(http.StatusServiceUnavailable, msgSuggestNotConfigured)
		return
	}
	query := strings.TrimSpace(c.PostForm("query"))
	if query == "" || len(query) > maxQueryLength {
		c.String(http.StatusBadRequest, "Invalid query.")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	if _, err := h.Grades.SuggestGrades(ctx, query); err != nil {
		logger.Default.With("error", err.Error()).Error("could not suggest grades")
		msg := html.EscapeString("Could not suggest grades: " + err.Error())
		c.Data(http.StatusOK, "text/html; charset=utf-8",
			[]byte(`<p role="alert" class="rounded-lg border border-red-300 bg-red-50 px-3 py-2 text-red-800">`+msg+`</p>`))
		return
	}
	c.Header("HX-Refresh", "true")
	c.Status(http.StatusOK)
}
