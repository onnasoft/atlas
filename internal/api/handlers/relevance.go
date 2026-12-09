package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/web"
	"github.com/onnasoft/atlas/internal/assistant"
	"github.com/onnasoft/atlas/internal/jobs"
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
	// reportBusy is set while a report is being calculated, so every page shows it and nobody starts another.
	reportBusy atomic.Bool

	Searcher   relevance.Searcher // nil if the storage is not configured
	Store      relevance.Store    // nil if there is no database
	Candidates CandidateReviewer  // nil if there is no database
	// SuggestQueries runs the assistant and saves its proposed queries. nil if it is not configured.
	SuggestQueries func(ctx context.Context) (assistant.Result, error)
	// Grades suggests grades for a query's results. nil if it is not configured.
	Grades GradeSuggester
	// Languages lists the languages of the index, for the language filter. nil: no filter.
	Languages LanguageLister
	// Reports keeps the last report. nil: the report is calculated on every visit.
	Reports ReportSnapshots
	// Sections reads the full text of a result, so a person can grade it with all the context. nil if the
	// storage is not configured.
	Sections SectionReader
	// Jobs runs the slow actions in the background. Policy decides what needs expert review.
	Jobs   *jobs.Runner
	Policy *assistant.Policy
}

// GradeSuggester suggests grades for a query and reads them back. A suggestion is never a judgment.
type GradeSuggester interface {
	SuggestGrades(ctx context.Context, query string) (assistant.GradeSummary, error)
	Suggestions(ctx context.Context, query string) (map[string]assistant.Suggestion, error)
	Reject(ctx context.Context, query, chunkID string) error
	Reset(ctx context.Context, query string) error
}

// SectionReader returns the text of every section of a document, by section id.
type SectionReader interface {
	Chunks(ctx context.Context, documentID string) (map[string]string, error)
}

// CandidateReviewer lists the candidate queries proposed by the assistant and changes their status.
type CandidateReviewer interface {
	List(ctx context.Context) ([]assistant.Stored, error)
	SetStatus(ctx context.Context, query, status string) (assistant.Stored, bool, error)
	SetEvaluated(ctx context.Context, query string, evaluated bool) (bool, error)
}

// validCandidateStatus lists the statuses a person can set on a candidate query.
var validCandidateStatus = map[string]bool{"candidate": true, "approved": true, "rejected": true}

// relevancePage is the data for the full page.
type relevancePage struct {
	pageData
	Query      string
	ReportBusy bool
	Language   string // limits the search to one language; "" is every language
	// ListLanguage limits the suggested queries shown to one language; "" is every language.
	ListLanguage string
	Languages    []string // the languages to choose from
	Notice       string
	Enabled      bool
	Rows         []judgmentRow
	Candidates   []assistant.Stored // the suggested queries on this page
	// CandidatePager links to the other pages of suggested queries.
	CandidatePager pager
	CanSuggest     bool
	// CanSuggestGrades enables the button that asks the assistant for grades on this query's results.
	CanSuggestGrades bool
	// IsCandidate, Evaluated and NextQuery describe the query being viewed: whether it is one of the suggested
	// queries, whether a person closed it, and the next open query to take after it.
	IsCandidate bool
	Evaluated   bool
	NextQuery   string
	// HumanGrades counts the results a person has graded for this query. Suggest grades is disabled while
	// it is not zero: Reset grades must come first.
	HumanGrades int
	// Pending lists the results that still lack a person's grade, so none is skipped. Results marked as
	// sensitive have no suggestion, so they stay pending until a person grades them.
	Pending []pendingItem
	// AllGraded is true when every result of the query has a grade from a person.
	AllGraded     bool
	CandidatesJob jobView
	GradesJob     jobView
	// QueryExpert is set when the query itself is sensitive: no grades are suggested for it.
	QueryExpert     bool
	QueryExpertTerm string
}

// judgmentRow is a search result with its current grade. Grade is -1 if it is unjudged.
type judgmentRow struct {
	Query      string
	ChunkID    string
	DocumentID string
	// Full is the whole section, rendered as HTML.
	Full    template.HTML
	URL     string
	Title   string
	Heading string
	Snippet template.HTML
	Grade   int
	Buttons []gradeButton
	// Suggested grade from the assistant, -1 if there is none. It is not a judgment.
	SuggestedGrade  int
	SuggestedReason string
	SuggestedLabel  string // the name of SuggestedGrade, for people to read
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
	Notice string
	// Busy means a report is being calculated: the page waits for it instead of showing one.
	Busy    bool
	Summary relevance.Comparison
	Queries []relevance.QueryResult
	// ComputedAt is when the report was calculated; Saved is true when it comes from the saved copy.
	ComputedAt time.Time
	Saved      bool
}

// ReportSnapshots keeps the last relevance report, so the page can show it without recalculating.
type ReportSnapshots interface {
	Save(ctx context.Context, payload []byte) error
	Load(ctx context.Context) (payload []byte, computedAt time.Time, found bool, err error)
}

// savedReport is what is stored: the averages and the per-query results.
type savedReport struct {
	Summary relevance.Comparison
	Queries []relevance.QueryResult
}

const ()

// Page shows the screen. With q, it runs the search and shows the results to judge.
func (h *RelevanceHandler) Page(c *gin.Context) {
	_, sess, _ := currentSession(c)
	data := relevancePage{
		pageData: pageData{
			Title: "Relevance", CSRFToken: sess.CSRFToken, Username: sess.Username,
			Initial: initial(sess.Username), Active: "relevance",
		},
		Query:    strings.TrimSpace(c.Query("q")),
		Language: languageParam(c.Query("language")),
	}
	if h.Languages != nil {
		if langs, err := h.Languages.Languages(c.Request.Context()); err == nil {
			data.Languages = langs
		}
	}

	switch {
	case h.Searcher == nil:
		data.Notice = msgRelevanceNoSearch
	case h.Store == nil:
		data.Notice = msgRelevanceNoDB
	default:
		data.Enabled = true
		data.ReportBusy = h.reportBusy.Load()
		data.CanSuggest = h.SuggestQueries != nil && h.Jobs != nil
		data.CanSuggestGrades = h.Grades != nil && h.Jobs != nil && !h.Policy.ExpertOnly()
		data.QueryExpert, data.QueryExpertTerm = h.Policy.IsSensitive(data.Query)
		data.CandidatesJob = h.jobView("candidates", "Generate suggestions", "/admin/relevance/suggest", "", "This can take a few minutes.")
		data.GradesJob = h.jobView("grades", "Suggest grades", "/admin/relevance/grades", data.Query, "This can take a few minutes.")
		if h.Candidates != nil {
			cands, err := h.Candidates.List(c.Request.Context())
			if err != nil {
				logger.Default.With("error", err.Error()).Error("could not list candidate queries")
			}
			cands = pendingFirst(cands)
			data.ListLanguage = languageParam(c.Query("qlang"))
			data.IsCandidate, data.Evaluated, data.NextQuery = focusFor(cands, data.Query, data.ListLanguage)
			// The language filter only narrows the list shown; the current query is always found in full.
			shown := cands
			if data.ListLanguage != "" {
				shown = nil
				for _, c := range cands {
					if c.Language == data.ListLanguage {
						shown = append(shown, c)
					}
				}
			}
			data.Candidates, data.CandidatePager = paginate(shown, data.Query, data.Language, data.ListLanguage, c.Query("page"))
		}
		if data.Query != "" && len(data.Query) <= maxQueryLength {
			rows, err := h.results(c.Request.Context(), data.Query, data.Language)
			if err != nil {
				logger.Default.With("error", err.Error()).Error("search for judging failed")
				data.Notice = "Storage did not respond to the search."
			}
			data.Rows = rows
			for _, r := range rows {
				if r.Grade >= 0 {
					data.HumanGrades++
				}
			}
			data.AllGraded = len(rows) > 0 && data.HumanGrades == len(rows)
			data.Pending = pendingOf(rows)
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
	j, ok := formJudgment(c)
	if !ok {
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

	c.Header("HX-Trigger", "relevance-changed")
	renderPartialHTML(c, "relevance", "relevance_block", blockRow(j, actual))
}

// formJudgment reads the query, result and document from a form. If the data is invalid it writes the
// error reply and returns false.
func formJudgment(c *gin.Context) (relevance.Judgment, bool) {
	j := relevance.Judgment{
		Query:      strings.TrimSpace(c.PostForm("query")),
		ChunkID:    strings.TrimSpace(c.PostForm("chunk_id")),
		DocumentID: strings.TrimSpace(c.PostForm("document_id")),
		URL:        strings.TrimSpace(c.PostForm("url")),
	}
	if j.Query == "" || len(j.Query) > maxQueryLength || j.ChunkID == "" || len(j.ChunkID) > 128 ||
		len(j.DocumentID) > 128 || len(j.URL) > maxURLPrefix {
		c.String(http.StatusBadRequest, "Invalid judgment data.")
		return j, false
	}
	return j, true
}

// blockRow is the state of a result's decision block after a change: the grade a person set, or -1.
// It never shows a suggestion, because a suggestion is only useful while the result is unjudged.
func blockRow(j relevance.Judgment, grade int) judgmentRow {
	return judgmentRow{
		Query: j.Query, ChunkID: j.ChunkID, DocumentID: j.DocumentID, URL: j.URL,
		Grade: grade, SuggestedGrade: -1, Buttons: buttons(grade),
	}
}

// AcceptSuggestion records the assistant's grade for a result as the person's judgment. The grade is read
// from the stored suggestion, so the form cannot change it.
func (h *RelevanceHandler) AcceptSuggestion(c *gin.Context) {
	if h.Store == nil || h.Grades == nil {
		c.String(http.StatusServiceUnavailable, msgSuggestNotConfigured)
		return
	}
	j, ok := formJudgment(c)
	if !ok {
		return
	}
	suggestions, err := h.Grades.Suggestions(c.Request.Context(), j.Query)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not read suggestions")
		c.String(http.StatusInternalServerError, "Could not read the suggestion.")
		return
	}
	s, found := suggestions[j.ChunkID]
	if !found || s.Rejected {
		c.String(http.StatusConflict, "There is no suggestion to accept.")
		return
	}
	j.Grade = s.Grade
	if err := h.Store.Set(c.Request.Context(), j); err != nil {
		logger.Default.With("error", err.Error()).Error("could not save relevance judgment")
		c.String(http.StatusInternalServerError, "Could not save the judgment.")
		return
	}
	c.Header("HX-Trigger", "relevance-changed")
	renderPartialHTML(c, "relevance", "relevance_block", blockRow(j, s.Grade))
}

// RejectSuggestion hides the assistant's suggestion for a result. The result stays unjudged.
func (h *RelevanceHandler) RejectSuggestion(c *gin.Context) {
	if h.Grades == nil {
		c.String(http.StatusServiceUnavailable, msgSuggestNotConfigured)
		return
	}
	j, ok := formJudgment(c)
	if !ok {
		return
	}
	if err := h.Grades.Reject(c.Request.Context(), j.Query, j.ChunkID); err != nil {
		logger.Default.With("error", err.Error()).Error("could not reject suggestion")
		c.String(http.StatusInternalServerError, "Could not reject the suggestion.")
		return
	}
	c.Header("HX-Trigger", "relevance-changed")
	renderPartialHTML(c, "relevance", "relevance_block", blockRow(j, -1))
}

// Report computes the report over all the judged queries.
// Report shows the saved relevance report. It is calculated only when there is none yet, or when the page
// asks to recalculate: then the new report is saved for the next visit.
func (h *RelevanceHandler) Report(c *gin.Context) {
	if h.Searcher == nil || h.Store == nil {
		renderPartialHTML(c, "relevance", "relevance_report", reportPage{Notice: msgRelevanceNoSearch})
		return
	}
	ctx := c.Request.Context()
	if h.reportBusy.Load() && c.Query("recalculate") != "1" {
		renderPartialHTML(c, "relevance", "relevance_report", reportPage{Busy: true})
		return
	}
	recalculate := c.Query("recalculate") == "1"
	if recalculate {
		if !h.reportBusy.CompareAndSwap(false, true) {
			renderPartialHTML(c, "relevance", "relevance_report", reportPage{Busy: true})
			return
		}
		defer h.reportBusy.Store(false)
	}
	if h.Reports != nil && !recalculate {
		payload, at, found, err := h.Reports.Load(ctx)
		if err != nil {
			logger.Default.With("error", err.Error()).Error("could not read the saved relevance report")
		} else if found {
			var saved savedReport
			if err := json.Unmarshal(payload, &saved); err == nil {
				renderPartialHTML(c, "relevance", "relevance_report", reportPage{Summary: saved.Summary, Queries: saved.Queries, ComputedAt: at, Saved: true})
				return
			}
		}
	}
	results, comparison, err := relevance.Report(ctx, h.Searcher, h.Store, relevanceK)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not compute the relevance report")
		renderPartialHTML(c, "relevance", "relevance_report", reportPage{Notice: "Could not compute the report. Check that storage is responding."})
		return
	}
	now := time.Now()
	if h.Reports != nil {
		payload, err := json.Marshal(savedReport{Summary: comparison, Queries: results})
		if err == nil {
			err = h.Reports.Save(ctx, payload)
		}
		if err != nil {
			logger.Default.With("error", err.Error()).Error("could not save the relevance report")
		}
	}
	renderPartialHTML(c, "relevance", "relevance_report", reportPage{Summary: comparison, Queries: results, ComputedAt: now})
}

// results gathers the first results of the lexical and of the hybrid search, without repeating chunks,
// and joins each one with the grade it already has. The order is by chunk id, not by score or by mode,
// so that whoever judges does not see where each result comes from.
func (h *RelevanceHandler) results(ctx context.Context, q, language string) ([]judgmentRow, error) {
	return h.resultsWith(ctx, q, language, true)
}

// resultsWith is results; withText says whether to read the full section of each result.
func (h *RelevanceHandler) resultsWith(ctx context.Context, q, language string, withText bool) ([]judgmentRow, error) {
	lexico, err := h.Searcher.LexicalSearch(ctx, search.Query{Text: q, Limit: relevanceK, Language: language})
	if err != nil {
		return nil, err
	}
	hibrido, err := h.Searcher.HybridSearch(ctx, search.Query{Text: q, Limit: relevanceK, Language: language})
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

	// The text of each document's sections, read once per document.
	texts := map[string]map[string]string{}
	for _, hit := range hits {
		if !withText || h.Sections == nil || hit.DocumentID == "" {
			continue
		}
		if _, ok := texts[hit.DocumentID]; ok {
			continue
		}
		chunks, err := h.Sections.Chunks(ctx, hit.DocumentID)
		if err != nil {
			logger.Default.With("error", err.Error()).Error("could not read the sections of a document")
		}
		texts[hit.DocumentID] = chunks
	}

	rows := make([]judgmentRow, 0, len(hits))
	for _, hit := range hits {
		grade := -1
		if g, ok := notas[hit.ChunkID]; ok {
			grade = g
		}
		row := judgmentRow{
			Query: q, ChunkID: hit.ChunkID, DocumentID: hit.DocumentID, URL: hit.URL,
			Title: hit.Title, Heading: hit.Heading, Snippet: highlight(hit.Snippet),
			Full:  sectionHTML(texts[hit.DocumentID][hit.ChunkID], hit.Snippet),
			Grade: grade, SuggestedGrade: -1,
		}
		if sug, ok := sugeridas[hit.ChunkID]; ok && grade < 0 && !sug.Rejected {
			row.SuggestedGrade, row.SuggestedReason = sug.Grade, sug.Reason
			row.SuggestedLabel = gradeLabel(sug.Grade)
		}
		if grade < 0 {
			if sensitive, _ := h.Policy.IsSensitive(hit.Title + " " + hit.Snippet); sensitive {
				row.ExpertOnly = true
			}
		}
		row.Buttons = buttonsWith(grade, row.SuggestedGrade)
		rows = append(rows, row)
	}
	// Results still to grade come first; graded ones go last. The sort keeps the order of the search otherwise.
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Grade < 0 && rows[j].Grade >= 0 })
	return rows, nil
}

// buttons marks the button of the current grade. grade -1 means unjudged.
func buttons(grade int) []gradeButton {
	return buttonsWith(grade, -1)
}

// buttonsWith also marks the grade the assistant suggests, when there is one and nobody has graded yet.
// gradeLabels are the names people see for the grades 0, 1 and 2.
var gradeLabels = [3]string{"Not relevant", "Relevant", "Highly relevant"}

// gradeLabel returns the name of a grade, or "" if it is not one of 0, 1 or 2.
func gradeLabel(grade int) string {
	if grade < 0 || grade >= len(gradeLabels) {
		return ""
	}
	return gradeLabels[grade]
}

// gradeIconClass colors a grade button: red for not relevant, amber for relevant, green for highly relevant,
// and gray for unjudged. The active one is filled.
func gradeIconClass(value string, active bool) string {
	switch value {
	case "0":
		if active {
			return "bg-red-600 text-white ring-red-600"
		}
		return "text-red-700 ring-red-300 hover:bg-red-50"
	case "1":
		if active {
			return "bg-amber-500 text-white ring-amber-500"
		}
		return "text-amber-700 ring-amber-300 hover:bg-amber-50"
	case "2":
		if active {
			return "bg-emerald-600 text-white ring-emerald-600"
		}
		return "text-emerald-700 ring-emerald-300 hover:bg-emerald-50"
	}
	if active {
		return "bg-slate-500 text-white ring-slate-500"
	}
	return "text-slate-500 ring-slate-300 hover:bg-slate-50"
}

func buttonsWith(grade, suggested int) []gradeButton {
	options := []struct{ value, label string }{
		{"0", gradeLabels[0]}, {"1", gradeLabels[1]}, {"2", gradeLabels[2]}, {"clear", "Unjudged"},
	}
	out := make([]gradeButton, 0, len(options))
	for _, o := range options {
		active := (o.value == "clear" && grade < 0) || o.value == strconv.Itoa(grade)
		isSuggested := grade < 0 && suggested >= 0 && o.value == strconv.Itoa(suggested)
		out = append(out, gradeButton{Value: o.value, Label: o.label, Class: gradeIconClass(o.value, active), Active: active, Suggested: isSuggested})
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

// jobView is what the page shows for a background action: its button, its progress and its last result.
type jobView struct {
	Name, Label, Action, Query, Hint string
	// Confirm is what the confirmation dialog asks before the job starts.
	Confirm         string
	Running, Failed bool
	Message         string
}

// jobConfirm is the question asked before each background job starts.
var jobConfirm = map[string]string{
	"candidates": "The assistant reads sample documents in each language and proposes new queries. It can take a few minutes and calls the model once per language.",
	"grades":     "The suggested grades are only suggestions: each result still needs your accept or your own grade.",
}

// jobView reads the state of a background job. The model and storage calls can take minutes, so the
// page shows the job instead of waiting for it.
func (h *RelevanceHandler) jobView(name, label, action, query, hint string) jobView {
	v := jobView{Name: name, Label: label, Action: action, Query: query, Hint: hint, Confirm: jobConfirm[name]}
	if h.Jobs == nil {
		return v
	}
	st := h.Jobs.Status(name)
	v.Running, v.Failed, v.Message = st.Running, st.Failed, st.Message
	return v
}

// startJob runs an action in the background and replies with the job panel, which polls until it ends.
func (h *RelevanceHandler) startJob(c *gin.Context, name, label, action, query, hint string,
	run func(ctx context.Context) (string, error)) {
	if h.Jobs == nil {
		c.String(http.StatusServiceUnavailable, msgSuggestNotConfigured)
		return
	}
	h.Jobs.Start(name, run)
	renderPartialHTML(c, "relevance", "relevance_job", h.jobView(name, label, action, query, hint))
}

// Suggest starts the search for new candidate queries in the background.
func (h *RelevanceHandler) Suggest(c *gin.Context) {
	if h.SuggestQueries == nil {
		c.String(http.StatusServiceUnavailable, msgSuggestNotConfigured)
		return
	}
	h.startJob(c, "candidates", "Generate suggestions", "/admin/relevance/suggest", "", "This can take a few minutes.",
		func(ctx context.Context) (string, error) {
			res, err := h.SuggestQueries(ctx)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Added %d new query(ies); %d proposed in total.", res.Added, len(res.Candidates)), nil
		})
}

// ResetGrades deletes every human grade and every AI suggestion for a query, so the assistant can grade it
// again. The page asks for confirmation before it sends the request.
func (h *RelevanceHandler) ResetGrades(c *gin.Context) {
	if h.Store == nil || h.Grades == nil {
		c.String(http.StatusServiceUnavailable, msgSuggestNotConfigured)
		return
	}
	query := strings.TrimSpace(c.PostForm("query"))
	if query == "" || len(query) > maxQueryLength {
		c.String(http.StatusBadRequest, "Invalid query.")
		return
	}
	ctx := c.Request.Context()
	if err := h.Store.ClearQuery(ctx, query); err != nil {
		logger.Default.With("error", err.Error()).Error("could not clear relevance judgments")
		c.String(http.StatusInternalServerError, "Could not reset the human grades.")
		return
	}
	if err := h.Grades.Reset(ctx, query); err != nil {
		logger.Default.With("error", err.Error()).Error("could not clear suggestions")
		c.String(http.StatusInternalServerError, "Could not reset the suggestions.")
		return
	}
	// The evaluation was based on the grades just removed, so the query is open again.
	if h.Candidates != nil {
		if _, err := h.Candidates.SetEvaluated(ctx, query, false); err != nil {
			logger.Default.With("error", err.Error()).Error("could not reopen the candidate query")
			c.String(http.StatusInternalServerError, "Could not reopen the query.")
			return
		}
	}
	c.Header("HX-Refresh", "true")
	c.String(http.StatusOK, "")
}

// candidateFocus finds the query being viewed among the suggested queries. next is the first query after it
// (wrapping around) that is still open: not closed and not rejected. It is empty if there is none.
func candidateFocus(cands []assistant.Stored, query string) (isCandidate, evaluated bool, next string) {
	return focusFor(cands, query, "")
}

// focusFor says whether the query is a suggested one, whether it is evaluated, and which query comes next.
// The next query is taken from the language being listed, when one is chosen, so "Take next query" stays in
// that language. The current query is always found in the full list.
func focusFor(cands []assistant.Stored, query, listLanguage string) (isCandidate, evaluated bool, next string) {
	idx := -1
	for i, c := range cands {
		if c.Query == query {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, false, ""
	}
	// The next query stays in the language being listed, or else in the language of the current query, so it
	// does not depend on the address the page was opened from.
	lang := listLanguage
	if lang == "" {
		lang = cands[idx].Language
	}
	pool := make([]assistant.Stored, 0, len(cands))
	for _, c := range cands {
		if c.Language == lang || c.Query == query {
			pool = append(pool, c)
		}
	}
	pos := -1
	for i, c := range pool {
		if c.Query == query {
			pos = i
			break
		}
	}
	evaluated = cands[idx].Evaluated
	for k := 1; k <= len(pool); k++ {
		c := pool[(pos+k+len(pool))%len(pool)]
		if c.Query != query && !c.Evaluated && c.Status != "rejected" {
			return true, evaluated, c.Query
		}
	}
	return true, evaluated, ""
}

// evaluateView is what the evaluate controls need to show for a query.
type evaluateView struct {
	Query        string
	Language     string
	ListLanguage string
	IsCandidate  bool
	Evaluated    bool
	AllGraded    bool
	Pending      []pendingItem
	NextQuery    string
}

// languageParam keeps a language code from the address if it is a plain code such as "es"; anything else
// means every language.
func languageParam(raw string) string {
	lang := strings.ToLower(strings.TrimSpace(raw))
	if len(lang) < 2 || len(lang) > 3 {
		return ""
	}
	for _, r := range lang {
		if r < 'a' || r > 'z' {
			return ""
		}
	}
	return lang
}

// pendingFirst orders the suggested queries so the ones still to act on come first: to approve, then to
// evaluate, then the evaluated ones, and rejected ones last. Within each group the order is kept.
func pendingFirst(cands []assistant.Stored) []assistant.Stored {
	rank := func(c assistant.Stored) int {
		switch {
		case c.Status == "rejected":
			return 3
		case c.Evaluated:
			return 2
		case c.Status == "candidate":
			return 0
		default:
			return 1
		}
	}
	out := append([]assistant.Stored(nil), cands...)
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// candidatesPerPage is how many suggested queries a page shows.
const candidatesPerPage = 10

// pager links between the pages of a list. It is empty when the list fits on one page.
type pager struct {
	Prev, Next string
	Links      []pageLink
}

// pageLink is one numbered page of the list.
type pageLink struct {
	Number  int
	URL     string
	Current bool
}

// paginate returns the items of the requested page, and the links to the others. A missing or invalid page
// number shows the first page; a page past the end shows the last one.
func paginate(items []assistant.Stored, query, language, listLanguage, page string) ([]assistant.Stored, pager) {
	pages := (len(items) + candidatesPerPage - 1) / candidatesPerPage
	if pages <= 1 {
		return items, pager{}
	}
	current, err := strconv.Atoi(page)
	if err != nil || current < 1 {
		current = 1
	}
	if current > pages {
		current = pages
	}
	start := (current - 1) * candidatesPerPage
	end := min(start+candidatesPerPage, len(items))

	p := pager{}
	if current > 1 {
		p.Prev = pageURL(query, language, listLanguage, current-1)
	}
	if current < pages {
		p.Next = pageURL(query, language, listLanguage, current+1)
	}
	for n := 1; n <= pages; n++ {
		p.Links = append(p.Links, pageLink{Number: n, URL: pageURL(query, language, listLanguage, n), Current: n == current})
	}
	return items[start:end], p
}

// pageURL is the address of one page of the suggested queries, keeping the query being judged.
func pageURL(query, language, listLanguage string, n int) string {
	v := url.Values{}
	if query != "" {
		v.Set("q", query)
	}
	if language != "" {
		v.Set("language", language)
	}
	if listLanguage != "" {
		v.Set("qlang", listLanguage)
	}
	v.Set("page", strconv.Itoa(n))
	return "/admin/relevance?" + v.Encode()
}

// pendingItem is a result that still needs a person's grade.
type pendingItem struct {
	ChunkID string
	Title   string
	Expert  bool // sensitive: no suggestion, a person must grade it
}

// pendingOf lists the results without a person's grade, in the order they appear on the page.
func pendingOf(rows []judgmentRow) []pendingItem {
	var out []pendingItem
	for _, r := range rows {
		if r.Grade < 0 {
			out = append(out, pendingItem{ChunkID: r.ChunkID, Title: r.Title, Expert: r.ExpertOnly})
		}
	}
	return out
}

// evaluateState reads whether the query is a suggested one, whether it is closed, whether every result has a
// person's grade, and which query comes next.
func (h *RelevanceHandler) evaluateState(ctx context.Context, query, language, listLanguage string) (evaluateView, error) {
	v := evaluateView{Query: query, Language: language, ListLanguage: listLanguage}
	if h.Candidates == nil || query == "" {
		return v, nil
	}
	cands, err := h.Candidates.List(ctx)
	if err != nil {
		return v, err
	}
	cands = pendingFirst(cands)
	v.IsCandidate, v.Evaluated, v.NextQuery = focusFor(cands, query, listLanguage)
	if !v.IsCandidate {
		return v, nil
	}
	// The states only count grades, so the section texts are not read here: that keeps the refresh fast.
	rows, err := h.resultsWith(ctx, query, language, false)
	if err != nil {
		return v, err
	}
	graded := 0
	for _, r := range rows {
		if r.Grade >= 0 {
			graded++
		}
	}
	v.AllGraded = len(rows) > 0 && graded == len(rows)
	v.Pending = pendingOf(rows)
	return v, nil
}

// EvaluateControls renders the evaluate controls of a query again. The page asks for it after a result is
// graded, so "Mark as evaluated" appears as soon as the last result has a grade, without reloading the page.
func (h *RelevanceHandler) EvaluateControls(c *gin.Context) {
	query := strings.TrimSpace(c.Query("q"))
	if query == "" || len(query) > maxQueryLength {
		c.String(http.StatusBadRequest, "Invalid query.")
		return
	}
	v, err := h.evaluateState(c.Request.Context(), query, languageParam(c.Query("language")), languageParam(c.Query("qlang")))
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not read the state of the query")
		c.String(http.StatusInternalServerError, "Could not read the query.")
		return
	}
	renderPartialHTML(c, "relevance", "relevance_evaluate", v)
}

// Evaluate closes a suggested query, or reopens it. It leaves the query's status alone, so an approved query
// stays approved for the report.
func (h *RelevanceHandler) Evaluate(c *gin.Context) {
	if h.Candidates == nil {
		c.String(http.StatusServiceUnavailable, msgRelevanceNoDB)
		return
	}
	query := strings.TrimSpace(c.PostForm("query"))
	if query == "" || len(query) > maxQueryLength {
		c.String(http.StatusBadRequest, "Invalid query.")
		return
	}
	evaluated := c.PostForm("evaluated") == "1"
	found, err := h.Candidates.SetEvaluated(c.Request.Context(), query, evaluated)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not mark candidate query as evaluated")
		c.String(http.StatusInternalServerError, "Could not update the query.")
		return
	}
	if !found {
		c.String(http.StatusNotFound, "No such suggested query.")
		return
	}
	c.Header("HX-Refresh", "true")
	c.String(http.StatusOK, "")
}

// SuggestGrades starts the grade suggestions for a query in the background.
func (h *RelevanceHandler) SuggestGrades(c *gin.Context) {
	if h.Grades == nil || h.Policy.ExpertOnly() {
		c.String(http.StatusServiceUnavailable, msgSuggestNotConfigured)
		return
	}
	query := strings.TrimSpace(c.PostForm("query"))
	if query == "" || len(query) > maxQueryLength {
		c.String(http.StatusBadRequest, "Invalid query.")
		return
	}
	h.startJob(c, "grades", "Suggest grades", "/admin/relevance/grades", query, "This can take a few minutes.",
		func(ctx context.Context) (string, error) {
			sum, err := h.Grades.SuggestGrades(ctx, query)
			if err != nil {
				return "", err
			}
			switch {
			case sum.QueryExpert:
				return "This query needs expert review: no suggestions were made.", nil
			case sum.Suggested == 0 && sum.ExpertOnly == 0:
				return "Every result is already graded by a person; nothing to suggest.", nil
			}
			return fmt.Sprintf("%d suggestion(s) added, waiting for your grade. %d result(s) are sensitive and were left for an expert, without a suggestion.", sum.Suggested, sum.ExpertOnly), nil
		})
}

// JobStatus reports the state of a background job to its panel. When the job has just finished, the page
// refreshes once so the results appear.
func (h *RelevanceHandler) JobStatus(c *gin.Context) {
	name := c.Param("name")
	if name != "candidates" && name != "grades" {
		c.String(http.StatusNotFound, "Unknown job.")
		return
	}
	if h.Jobs == nil {
		c.String(http.StatusServiceUnavailable, msgSuggestNotConfigured)
		return
	}
	if !h.Jobs.Status(name).Running && h.Jobs.Acknowledge(name) {
		c.Header("HX-Refresh", "true")
	}
	label := map[string]string{"candidates": "Generate suggestions", "grades": "Suggest grades"}[name]
	action := map[string]string{"candidates": "/admin/relevance/suggest", "grades": "/admin/relevance/grades"}[name]
	query := ""
	if name == "grades" {
		query = strings.TrimSpace(c.Query("q"))
	}
	renderPartialHTML(c, "relevance", "relevance_job", h.jobView(name, label, action, query, "This can take a few minutes."))
}
