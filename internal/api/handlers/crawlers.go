package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/logger"
)

// CrawlersHandler atiende la pantalla de rastreadores: qué dominios se rastrean, cómo va cada uno
// y detener uno.
type CrawlersHandler struct {
	Crawl CrawlAdmin // nil si el rastreador está desactivado
}

type crawlersPage struct {
	pageData
	Enabled bool
	Notice  string
}

// crawlerNotice es un aviso en un fragmento; Warn lo muestra como advertencia.
type crawlerNotice struct {
	Message string
	Warn    bool
}

// crawlerRow es una fila de la tabla de rastreadores.
type crawlerRow struct {
	Host      string
	URL       string
	Added     string
	Documents int
	Done      int
	Pending   int
	InFlight  int
	Failed    int
	Dead      int
	Last      string
}

const (
	msgCrawlersNone     = "No domains are being crawled. Add one from the Indexing page."
	msgCrawlerNotFound  = "That domain is not being crawled."
	msgCrawlerNoHost    = "Choose a domain to stop."
	msgCrawlerRemoveErr = "Could not stop the domain. Try again."
)

// Page muestra la pantalla de rastreadores. La tabla se carga y se refresca sola.
func (h *CrawlersHandler) Page(c *gin.Context) {
	_, sess, _ := currentSession(c)
	data := crawlersPage{
		pageData: pageData{
			Title: "Crawlers", CSRFToken: sess.CSRFToken, Username: sess.Username,
			Initial: initial(sess.Username), Active: "crawlers",
		},
		Enabled: h.Crawl != nil,
	}
	if h.Crawl == nil {
		data.Notice = msgIndexingNoCrawler
	}
	renderHTML(c, http.StatusOK, "crawlers", data)
}

// List muestra cada dominio con sus contadores.
func (h *CrawlersHandler) List(c *gin.Context) {
	if h.Crawl == nil {
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgIndexingNoCrawler, Warn: true})
		return
	}
	ctx := c.Request.Context()
	seeds, err := h.Crawl.ListSeeds(ctx)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("no se pudieron listar las semillas")
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: "Could not read the domains.", Warn: true})
		return
	}
	summaries, err := h.Crawl.Progress(ctx)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("no se pudo leer el progreso de los rastreadores")
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: "Could not read progress.", Warn: true})
		return
	}
	byHost := make(map[string]crawler.HostSummary, len(summaries))
	for _, s := range summaries {
		byHost[s.Host] = s
	}

	rows := make([]crawlerRow, 0, len(seeds))
	for _, seed := range seeds {
		s := byHost[seed.Host]
		row := crawlerRow{
			Host: seed.Host, URL: seed.URL, Added: seed.AddedAt.Format(time.DateTime),
			Documents: s.Documents, Done: s.States["done"], Pending: s.States["pending"], InFlight: s.States["in_flight"],
			Failed: s.States["failed"], Dead: s.States["dead"], Last: "—",
		}
		if !s.LastActivity.IsZero() {
			row.Last = s.LastActivity.Format(time.DateTime)
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Host < rows[j].Host })
	renderPartialHTML(c, "crawlers", "crawlers_list", rows)
}

// Stop quita el dominio del alcance del rastreador. Sus URLs pendientes pasan a omitidas y los
// documentos ya guardados se quedan en el almacenamiento.
func (h *CrawlersHandler) Stop(c *gin.Context) {
	if h.Crawl == nil {
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgIndexingNoCrawler, Warn: true})
		return
	}
	host := strings.ToLower(strings.TrimSpace(c.PostForm("host")))
	if host == "" {
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgCrawlerNoHost, Warn: true})
		return
	}
	err := h.Crawl.RemoveSeed(c.Request.Context(), host)
	switch {
	case errors.Is(err, crawler.ErrSeedNotFound):
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgCrawlerNotFound, Warn: true})
	case err != nil:
		logger.Default.With("host", host).With("error", err.Error()).Error("no se pudo detener el dominio")
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgCrawlerRemoveErr, Warn: true})
	default:
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{
			Message: fmt.Sprintf("Stopped crawling %s. Its saved documents stay in storage.", host),
		})
	}
}
