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

// CrawlersHandler serves the crawlers screen: which domains are crawled, how each one is doing
// and stopping one.
type CrawlersHandler struct {
	Crawl CrawlAdmin // nil if the crawler is disabled
}

type crawlersPage struct {
	pageData
	Enabled  bool
	Notice   string
	Revisits []revisitOption
}

// revisitOption is an option of the revisit interval; Selected marks the current one.
type revisitOption struct {
	Value    string
	Label    string
	Selected bool
}

// revisitChoices are the intervals the panel offers. Only these are accepted when saving.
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

// crawlerNotice is a notice in a fragment; Warn shows it as a warning.
type crawlerNotice struct {
	Message string
	Warn    bool
}

// crawlerRow is a row of the crawlers table.
type crawlerRow struct {
	Revisits  []revisitOption // domain interval; "default" if it uses the global one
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

// Page shows the crawlers screen. The table loads and refreshes by itself.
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

// List shows each domain with its counters.
func (h *CrawlersHandler) List(c *gin.Context) {
	if h.Crawl == nil {
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgIndexingNoCrawler, Warn: true})
		return
	}
	ctx := c.Request.Context()
	seeds, err := h.Crawl.ListSeeds(ctx)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not list the seeds")
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: "Could not read the domains.", Warn: true})
		return
	}
	summaries, err := h.Crawl.Progress(ctx)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not read the crawlers' progress")
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: "Could not read progress.", Warn: true})
		return
	}
	overrides, err := h.Crawl.HostRevisits(ctx)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not read the per-domain intervals")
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

// Stop removes the domain from the crawler's scope. Its pending URLs move to skipped and the
// documents already stored stay in storage.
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
		logger.Default.With("host", host).With("error", err.Error()).Error("could not stop the domain")
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgCrawlerRemoveErr, Warn: true})
	default:
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{
			Message: fmt.Sprintf("Stopped crawling %s. Its saved documents stay in storage.", host),
		})
	}
}

// revisitOptionsFor builds the selector of a domain. Without its own interval it marks "default": the global one.
func revisitOptionsFor(own, global time.Duration) []revisitOption {
	ownValue := "default"
	if own > 0 {
		ownValue = revisitValue(own)
	}
	options := []revisitOption{{Value: "default", Label: "Default (" + revisitLabel(global) + ")", Selected: ownValue == "default"}}
	for _, o := range revisitChoices {
		options = append(options, revisitOption{Value: o.value, Label: o.label, Selected: ownValue == o.value})
	}
	return options
}

// revisitValue returns the panel option that corresponds to d; empty if it is not one of them.
func revisitValue(d time.Duration) string {
	for _, o := range revisitChoices {
		if o.d == d {
			return o.value
		}
	}
	return ""
}

// revisitLabel describes an interval for display.
func revisitLabel(d time.Duration) string {
	for _, o := range revisitChoices {
		if o.d == d {
			return o.label
		}
	}
	return "every " + d.String()
}

// SetRevisit saves the chosen revisit interval for the form's domain, or the global one if there is no
// domain. Visits already scheduled keep their date; the next ones use the new interval.
func (h *CrawlersHandler) SetRevisit(c *gin.Context) {
	if h.Crawl == nil {
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgIndexingNoCrawler, Warn: true})
		return
	}
	host := strings.ToLower(strings.TrimSpace(c.PostForm("host")))
	value := c.PostForm("interval")

	var d time.Duration
	label := "Default"
	if value != "default" || host == "" {
		var choice *struct {
			value, label string
			d            time.Duration
		}
		for i := range revisitChoices {
			if revisitChoices[i].value == value {
				choice = &revisitChoices[i]
			}
		}
		if choice == nil || (host == "" && value == "default") {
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
		logger.Default.With("error", err.Error()).Error("could not save the revisit interval")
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

// hostExists reports whether host is a domain being crawled.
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

// Reindex schedules the revisit of all the already indexed pages for now.
func (h *CrawlersHandler) Reindex(c *gin.Context) {
	if h.Crawl == nil {
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: msgIndexingNoCrawler, Warn: true})
		return
	}
	n, err := h.Crawl.ReindexAll(c.Request.Context())
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not schedule the reindex")
		renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{Message: "Could not schedule the reindex. Try again.", Warn: true})
		return
	}
	renderPartialHTML(c, "crawlers", "crawlers_notice", crawlerNotice{
		Message: fmt.Sprintf("%d page(s) scheduled to be fetched again now. The crawler works through them over the next few minutes.", n)})
}
