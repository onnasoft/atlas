package handlers

import (
	"context"
	"html"
	"html/template"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/web"
	"github.com/onnasoft/atlas/internal/logger"
	"github.com/onnasoft/atlas/internal/relevance"
	"github.com/onnasoft/atlas/internal/search"
)

// relevanceK is the depth used to evaluate queries: nDCG@10, MRR and recall@10.
const relevanceK = 10

const (
	msgRelevanceNoSearch = "Search is not available: set storage.url and storage.token in atlas.yaml."
	msgRelevanceNoDB     = "Judgments are stored in PostgreSQL: set database.url in atlas.yaml."
)

// RelevanceHandler serves the relevance judging page and its report.
type RelevanceHandler struct {
	Searcher relevance.Searcher // nil si el almacenamiento no está configurado
	Store    relevance.Store    // nil si no hay base de datos
}

// relevancePage son los datos de la página completa.
type relevancePage struct {
	pageData
	Query   string
	Notice  string
	Enabled bool
	Rows    []judgmentRow
}

// judgmentRow es un resultado de la búsqueda con su nota actual. Grade es -1 si está sin juzgar.
type judgmentRow struct {
	Query      string
	ChunkID    string
	DocumentID string
	URL        string
	Title      string
	Heading    string
	Snippet    template.HTML
	Grade      int
	Botones    []botonGrado
}

// botonGrado es un botón de nota. Activo indica que es la nota actual.
type botonGrado struct {
	Valor    string
	Etiqueta string
	Clase    string
	Activo   bool
}

// reportePage son los datos del informe.
type reportePage struct {
	Notice    string
	Resumen   relevance.Comparison
	Consultas []relevance.QueryResult
}

const (
	claseBoton       = "inline-flex items-center rounded-lg px-3 py-1.5 text-xs font-medium ring-1 transition"
	claseBotonInact  = "text-slate-600 ring-slate-300 hover:bg-slate-50"
	claseBotonActivo = "bg-sky-600 text-white ring-sky-600"
)

// Page muestra la pantalla. Con q, ejecuta la búsqueda y muestra los resultados para juzgarlos.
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
		if data.Query != "" && len(data.Query) <= maxQueryLength {
			rows, err := h.resultados(c.Request.Context(), data.Query)
			if err != nil {
				logger.Default.With("error", err.Error()).Error("search for judging failed")
				data.Notice = "Storage did not respond to the search."
			}
			data.Rows = rows
		}
	}
	renderHTML(c, http.StatusOK, "relevance", data)
}

// Judge guarda la nota de un resultado. Responde solo con el formulario de esa fila, que sustituye al anterior.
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

	grado := c.PostForm("grade")
	var err error
	actual := -1
	switch grado {
	case "0", "1", "2":
		j.Grade, _ = strconv.Atoi(grado)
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
	fila.Botones = botones(actual)
	renderPartialHTML(c, "relevance", "relevance_judge", fila)
}

// Report calcula el informe sobre todas las consultas juzgadas.
func (h *RelevanceHandler) Report(c *gin.Context) {
	if h.Searcher == nil || h.Store == nil {
		renderPartialHTML(c, "relevance", "relevance_report", reportePage{Notice: msgRelevanceNoSearch})
		return
	}
	resultados, comparacion, err := relevance.Report(c.Request.Context(), h.Searcher, h.Store, relevanceK)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not compute the relevance report")
		renderPartialHTML(c, "relevance", "relevance_report", reportePage{Notice: "Could not compute the report. Check that storage is responding."})
		return
	}
	renderPartialHTML(c, "relevance", "relevance_report", reportePage{Resumen: comparacion, Consultas: resultados})
}

// resultados junta los primeros resultados de la búsqueda léxica y de la híbrida, sin repetir fragmentos,
// y une cada uno con la nota que ya tiene. El orden es por id de fragmento, no por puntaje ni por modo,
// para que quien juzga no vea de dónde viene cada resultado.
func (h *RelevanceHandler) resultados(ctx context.Context, q string) ([]judgmentRow, error) {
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
		grado := -1
		if g, ok := notas[hit.ChunkID]; ok {
			grado = g
		}
		rows = append(rows, judgmentRow{
			Query: q, ChunkID: hit.ChunkID, DocumentID: hit.DocumentID, URL: hit.URL,
			Title: hit.Title, Heading: hit.Heading, Snippet: resaltar(hit.Snippet),
			Grade: grado, Botones: botones(grado),
		})
	}
	return rows, nil
}

// botones marca el botón de la nota actual. grado -1 significa sin juzgar.
func botones(grado int) []botonGrado {
	opciones := []struct{ valor, etiqueta string }{
		{"0", "Not relevant"}, {"1", "Relevant"}, {"2", "Highly relevant"}, {"clear", "Unjudged"},
	}
	out := make([]botonGrado, 0, len(opciones))
	for _, o := range opciones {
		activo := (o.valor == "clear" && grado < 0) || o.valor == strconv.Itoa(grado)
		clase := claseBotonInact
		if activo {
			clase = claseBotonActivo
		}
		out = append(out, botonGrado{Valor: o.valor, Etiqueta: o.etiqueta, Clase: claseBoton + " " + clase, Activo: activo})
	}
	return out
}

// resaltar escapa el fragmento y devuelve solo sus marcas <mark>. El texto de las páginas rastreadas
// nunca se interpreta como HTML.
func resaltar(s string) template.HTML {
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
