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
	Enabled  bool
	Notice   string
	Revisits []revisitOption
}

// revisitOption es una opción del intervalo de revisita; Selected marca la vigente.
type revisitOption struct {
	Value    string
	Label    string
	Selected bool
}

// revisitChoices son los intervalos que el panel ofrece. Solo estos se aceptan al guardar.
var revisitChoices = []struct {
	value, label string
	d            time.Duration
}{
	{"6h", "Every 6 hours", 6 * time.Hour},
	{"12h", "Every 12 hours", 12 * time.Hour},
	{"24h", "Every day", 24 * time.Hour},
	{"72h", "Every 3 days", 72 * time.Hour},
	{"168h", "Every week", 168 * time.Hour},
	{"720h", "Every 30 days", 720 * time.Hour},
}

// crawlerNotice es un aviso en un fragmento; Warn lo muestra como advertencia.
type crawlerNotice struct {
	Message string
	Warn    bool
}

// crawlerRow es una fila de la tabla de rastreadores.
type crawlerRow struct {
	Revisits  []revisitOption // intervalo del dominio; "default" si usa el global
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
	} else {
		current := h.Crawl.RevisitInterval(c.Request.Context())
		for _, o := range revisitChoices {
			data.Revisits = append(data.Revisits, revisitOption{Value: o.value, Label: o.label, Selected: o.d == current})
		}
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
	overrides, err := h.Crawl.HostRevisits(ctx)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("no se pudieron leer los intervalos por dominio")
		overrides = map[string]time.Duration{}
	}
	global := h.Crawl.RevisitInterval(ctx)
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
		row.Revisits = revisitOptionsFor(overrides[seed.Host], global)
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

// revisitOptionsFor arma el selector de un dominio. Sin intervalo propio marca "default": el global.
func revisitOptionsFor(propio, global time.Duration) []revisitOption {
	valorPropio := "default"
	if propio > 0 {
		valorPropio = valorDeRevisita(propio)
	}
	opciones := []revisitOption{{Value: "default", Label: "Default (" + etiquetaDeRevisita(global) + ")", Selected: valorPropio == "default"}}
	for _, o := range revisitChoices {
		opciones = append(opciones, revisitOption{Value: o.value, Label: o.label, Selected: valorPropio == o.value})
	}
	return opciones
}

// valorDeRevisita devuelve la opción del panel que corresponde a d; vacío si no es una de ellas.
func valorDeRevisita(d time.Duration) string {
	for _, o := range revisitChoices {
		if o.d == d {
			return o.value
		}
	}
	return ""
}

// etiquetaDeRevisita describe un intervalo para mostrarlo.
func etiquetaDeRevisita(d time.Duration) string {
	for _, o := range revisitChoices {
		if o.d == d {
			return o.label
		}
	}
	return "every " + d.String()
}

// SetRevisit guarda el intervalo de revisita elegido para el dominio del formulario, o el global si no
// hay dominio. Las visitas ya programadas conservan su fecha; las siguientes usan el nuevo intervalo.
func (h *CrawlersHandler) SetRevisit(c *gin.Context) {
	if h.Crawl == nil {
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgIndexingNoCrawler, Warn: true})
		return
	}
	host := strings.ToLower(strings.TrimSpace(c.PostForm("host")))
	valor := c.PostForm("interval")

	var d time.Duration
	label := "Default"
	if valor != "default" || host == "" {
		var choice *struct {
			value, label string
			d            time.Duration
		}
		for i := range revisitChoices {
			if revisitChoices[i].value == valor {
				choice = &revisitChoices[i]
			}
		}
		if choice == nil || (host == "" && valor == "default") {
			renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: "Choose one of the listed intervals.", Warn: true})
			return
		}
		d, label = choice.d, choice.label
	}
	if host != "" && !h.hostExists(c, host) {
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgCrawlerNotFound, Warn: true})
		return
	}

	if err := h.Crawl.SetHostRevisit(c.Request.Context(), host, d); err != nil {
		logger.Default.With("error", err.Error()).Error("no se pudo guardar el intervalo de revisita")
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: "Could not save the interval. Try again.", Warn: true})
		return
	}
	scope := "Default for all domains"
	if host != "" {
		scope = host
	}
	renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{
		Message: "Revisit interval saved for " + scope + ": " + label + ". Pages already scheduled keep their date; the next visits use the new interval."})
}

// hostExists indica si host es un dominio que se rastrea.
func (h *CrawlersHandler) hostExists(c *gin.Context, host string) bool {
	seeds, err := h.Crawl.ListSeeds(c.Request.Context())
	if err != nil {
		return false
	}
	for _, s := range seeds {
		if s.Host == host {
			return true
		}
	}
	return false
}

// Reindex programa para ya la revisita de todas las páginas ya indexadas.
func (h *CrawlersHandler) Reindex(c *gin.Context) {
	if h.Crawl == nil {
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgIndexingNoCrawler, Warn: true})
		return
	}
	n, err := h.Crawl.ReindexAll(c.Request.Context())
	if err != nil {
		logger.Default.With("error", err.Error()).Error("no se pudo programar la reindexación")
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: "Could not schedule the reindex. Try again.", Warn: true})
		return
	}
	renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{
		Message: fmt.Sprintf("%d page(s) scheduled to be fetched again now. The crawler works through them over the next few minutes.", n)})
}
