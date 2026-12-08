package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/logger"
)

const (
	msgIndexingNoCrawler = "The crawler is disabled. Set crawler.enabled: true in atlas.yaml and make sure NATS is running."
	msgIndexingNoFetcher = "Robots.txt checks are not available."
	msgDomainInvalid     = "Enter a valid domain, for example example.com."
	msgDomainNotPublic   = "Only public domains can be checked or indexed."
	msgDomainUnresolved  = "The domain does not resolve. Check the spelling."
)

// IndexingHandler atiende la pantalla de indexación: revisar el robots.txt de un dominio, iniciar su
// indexación y ver cómo va.
type IndexingHandler struct {
	Crawl     CrawlAdmin                          // nil si el rastreador está desactivado
	Fetcher   *crawler.Fetcher                    // nil si no hay descargador; sin él no se revisa robots.txt
	UserAgent string                              // el mismo que usa el rastreador
	HostCheck func(context.Context, string) error // nil: crawler.CheckPublicHost
}

// indexingPage son los datos de la página completa.
type indexingPage struct {
	pageData
	Enabled bool
	Notice  string
}

// indexingNotice es un aviso en un fragmento; Warn lo muestra como advertencia.
type indexingNotice struct {
	Message string
	Warn    bool
}

// robotsView es el resultado de revisar robots.txt de un dominio.
type robotsView struct {
	Domain   string // host, para mostrar
	RootURL  string // raíz del sitio con su esquema; es lo que se envía para indexar
	Label    string
	Report   crawler.RobotsReport
	CanStart bool
	Notice   string
	Warn     bool
}

// progressRow es una fila de la tabla de progreso.
type progressRow struct {
	Host      string
	Pending   int
	InFlight  int
	Done      int
	Failed    int
	Dead      int
	Skipped   int
	Documents int
	Last      string
}

// Page muestra la pantalla de indexación.
func (h *IndexingHandler) Page(c *gin.Context) {
	_, sess, _ := currentSession(c)
	data := indexingPage{
		pageData: pageData{
			Title: "Indexing", CSRFToken: sess.CSRFToken, Username: sess.Username,
			Initial: initial(sess.Username), Active: "indexing",
		},
		Enabled: h.Crawl != nil,
	}
	if h.Crawl == nil {
		data.Notice = msgIndexingNoCrawler
	}
	renderHTML(c, http.StatusOK, "indexing", data)
}

// Robots descarga el robots.txt del dominio y lo resume. No indexa nada.
func (h *IndexingHandler) Robots(c *gin.Context) {
	base, err := h.domain(c)
	if err != nil {
		renderPartialHTML(c, "indexing", "indexing_robots", robotsView{Notice: err.Error(), Warn: true})
		return
	}
	if h.Fetcher == nil {
		renderPartialHTML(c, "indexing", "indexing_robots", robotsView{Domain: base.Host, Notice: msgIndexingNoFetcher, Warn: true})
		return
	}

	rep, err := crawler.InspectRobots(c.Request.Context(), h.Fetcher, base.Scheme, base.Host, h.UserAgent)
	if err != nil {
		logger.Default.With("host", base.Host).With("error", err.Error()).Warning("no se pudo descargar robots.txt")
		renderPartialHTML(c, "indexing", "indexing_robots", robotsView{
			Domain: base.Host, Notice: fmt.Sprintf("Could not download robots.txt from %s.", base.Host), Warn: true,
		})
		return
	}
	renderPartialHTML(c, "indexing", "indexing_robots", robotsView{
		Domain: base.Host, RootURL: base.String(), Label: verdictLabel(rep.Verdict), Report: rep, CanStart: h.Crawl != nil,
	})
}

// Start añade el dominio al alcance del rastreador, que empieza a indexarlo.
func (h *IndexingHandler) Start(c *gin.Context) {
	if h.Crawl == nil {
		renderPartialHTML(c, "indexing", "indexing_notice", indexingNotice{Message: msgIndexingNoCrawler, Warn: true})
		return
	}
	base, err := h.domain(c)
	if err != nil {
		renderPartialHTML(c, "indexing", "indexing_notice", indexingNotice{Message: err.Error(), Warn: true})
		return
	}

	_, err = h.Crawl.AddSeed(c.Request.Context(), base.String())
	switch {
	case errors.Is(err, crawler.ErrSeedExists):
		renderPartialHTML(c, "indexing", "indexing_notice", indexingNotice{Message: base.Host + " is already being indexed."})
	case err != nil:
		logger.Default.With("host", base.Host).With("error", err.Error()).Error("no se pudo iniciar la indexación")
		renderPartialHTML(c, "indexing", "indexing_notice", indexingNotice{
			Message: "The domain was saved but could not be queued. It will be queued when Atlas restarts.", Warn: true,
		})
	default:
		renderPartialHTML(c, "indexing", "indexing_notice", indexingNotice{Message: "Indexing started for " + base.Host + "."})
	}
}

// Progress muestra la tabla de progreso de cada dominio. La página la recarga cada pocos segundos.
func (h *IndexingHandler) Progress(c *gin.Context) {
	if h.Crawl == nil {
		renderPartialHTML(c, "indexing", "indexing_notice", indexingNotice{Message: msgIndexingNoCrawler, Warn: true})
		return
	}
	summaries, err := h.Crawl.Progress(c.Request.Context())
	if err != nil {
		logger.Default.With("error", err.Error()).Error("no se pudo leer el progreso de la indexación")
		renderPartialHTML(c, "indexing", "indexing_notice", indexingNotice{Message: "Could not read progress.", Warn: true})
		return
	}
	rows := make([]progressRow, 0, len(summaries))
	for _, s := range summaries {
		row := progressRow{
			Host: s.Host, Pending: s.States["pending"], InFlight: s.States["in_flight"], Done: s.States["done"],
			Failed: s.States["failed"], Dead: s.States["dead"], Skipped: s.States["skipped"], Documents: s.Documents,
			Last: "—",
		}
		if !s.LastActivity.IsZero() {
			row.Last = s.LastActivity.Format(time.DateTime)
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Host < rows[j].Host })
	renderPartialHTML(c, "indexing", "indexing_progress", rows)
}

// domain lee el campo domain del formulario y devuelve la raíz del sitio, o un error para el usuario.
func (h *IndexingHandler) domain(c *gin.Context) (*url.URL, error) {
	raw := strings.TrimSpace(c.PostForm("domain"))
	if raw == "" {
		return nil, errors.New(msgDomainInvalid)
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := crawler.Normalize(raw)
	if err != nil {
		return nil, errors.New(msgDomainInvalid)
	}
	check := h.HostCheck
	if check == nil {
		check = crawler.CheckPublicHost
	}
	if err := check(c.Request.Context(), u.Host); err != nil {
		if errors.Is(err, crawler.ErrUnresolvable) {
			return nil, errors.New(msgDomainUnresolved)
		}
		return nil, errors.New(msgDomainNotPublic)
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"}, nil
}

// verdictLabel explica el veredicto de robots.txt en una frase para la persona que decide.
func verdictLabel(v string) string {
	switch v {
	case crawler.VerdictAllowed:
		return "No restrictions: Atlas can crawl the whole site."
	case crawler.VerdictRestrict:
		return "robots.txt restricts some paths for Atlas. Atlas will skip them."
	case crawler.VerdictNoRobots:
		return "No robots.txt: Atlas can crawl the whole site."
	case crawler.VerdictBlocked:
		return "The server returned an error for robots.txt. Atlas will not crawl this site."
	}
	return ""
}
