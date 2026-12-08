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

// IndexingHandler serves the indexing screen: checking a domain's robots.txt, starting its
// indexing and checking how it is going.
type IndexingHandler struct {
	Crawl     CrawlAdmin                          // nil if the crawler is disabled
	Fetcher   *crawler.Fetcher                    // nil if there is no downloader; without it robots.txt is not checked
	UserAgent string                              // the same one the crawler uses
	HostCheck func(context.Context, string) error // nil: crawler.CheckPublicHost
}

// indexingPage is the data of the full page.
type indexingPage struct {
	pageData
	Enabled bool
	Notice  string
}

// indexingNotice is a notice in a fragment; Warn shows it as a warning.
type indexingNotice struct {
	Message string
	Warn    bool
}

// robotsView is the result of checking a domain's robots.txt.
type robotsView struct {
	Domain   string // host, for display
	RootURL  string // site root with its scheme; this is what is sent to index
	Label    string
	Report   crawler.RobotsReport
	CanStart bool
	Notice   string
	Warn     bool
}

// progressRow is a row of the progress table.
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

// Page shows the indexing screen.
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

// Robots downloads the domain's robots.txt and summarizes it. It indexes nothing.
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
		logger.Default.With("host", base.Host).With("error", err.Error()).Warning("could not download robots.txt")
		renderPartialHTML(c, "indexing", "indexing_robots", robotsView{
			Domain: base.Host, Notice: fmt.Sprintf("Could not download robots.txt from %s.", base.Host), Warn: true,
		})
		return
	}
	renderPartialHTML(c, "indexing", "indexing_robots", robotsView{
		Domain: base.Host, RootURL: base.String(), Label: verdictLabel(rep.Verdict), Report: rep, CanStart: h.Crawl != nil,
	})
}

// Start adds the domain to the crawler's scope, which starts indexing it.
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
		logger.Default.With("host", base.Host).With("error", err.Error()).Error("could not start indexing")
		renderPartialHTML(c, "indexing", "indexing_notice", indexingNotice{
			Message: "The domain was saved but could not be queued. It will be queued when Atlas restarts.", Warn: true,
		})
	default:
		renderPartialHTML(c, "indexing", "indexing_notice", indexingNotice{Message: "Indexing started for " + base.Host + "."})
	}
}

// Progress shows the progress table of each domain. The page reloads it every few seconds.
func (h *IndexingHandler) Progress(c *gin.Context) {
	if h.Crawl == nil {
		renderPartialHTML(c, "indexing", "indexing_notice", indexingNotice{Message: msgIndexingNoCrawler, Warn: true})
		return
	}
	summaries, err := h.Crawl.Progress(c.Request.Context())
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not read the indexing progress")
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

// domain reads the domain field of the form and returns the site root, or an error for the user.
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

// verdictLabel explains the robots.txt verdict in one sentence for the person who decides.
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
