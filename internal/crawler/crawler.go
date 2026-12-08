package crawler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/onnasoft/atlas/internal/browser"
	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/logger"
)

const (
	// maxSitemapDocs limits how many sitemaps are read per host, counting the children of an index.
	maxSitemapDocs = 20
	// dispatchInterval is how often the scheduler looks for due URLs.
	dispatchInterval = time.Second
)

// Config controls the crawl.
type Config struct {
	UserAgent       string        // sent with every request and used for robots.txt
	MaxDepth        int           // maximum hops from a seed
	MaxPagesPerHost int           // maximum pages downloaded per host in this run
	DelayPerHost    time.Duration // minimum wait between requests to the same host
	Workers         int           // tasks processed in parallel
	RevisitInterval time.Duration // how often an already processed page is visited again
	MaxAttempts     int           // attempts before a URL is marked dead
	Lease           time.Duration // time a worker has to finish an attempt
	DispatchBatch   int           // URLs dispatched per scheduler cycle
	SkipQueryURLs   bool          // do not discover or download URLs with a query string (?a=b)
}

// excludedByQuery reports whether the policy drops a URL because it has query parameters.
func (c *Crawler) excludedByQuery(u *url.URL) bool {
	return c.cfg.SkipQueryURLs && u.RawQuery != ""
}

// Crawler coordinates the persistent state, the queue, the downloads and the policy of each host.
type Crawler struct {
	cfg         Config
	state       CrawlState
	frontier    *Frontier
	fetcher     *Fetcher
	limiter     *HostLimiter
	seeds       *seedStore
	index       document.Index   // nil: content is not processed
	sink        document.Sink    // nil: documents are processed but not stored
	browser     browser.Renderer // nil: pages are not rendered with JavaScript
	hostRenders HostRenders      // per-host decision; only used with browser
	probes      int              // samples taken before deciding a host's mode
	reviseAfter time.Duration    // after this, a host's decision is observed again
	settings    Settings         // settings changeable from the admin panel; nil: cfg is used

	mu    sync.RWMutex        // protects scope, hosts and the page counters
	scope map[string]struct{} // allowed hosts: the seed hosts
	hosts map[string]*hostState
}

// hostState holds what is known about a host during the run.
type hostState struct {
	mu     sync.Mutex // serializes loading robots.txt and sitemaps
	robots *Robots
	pages  int
}

// New connects the crawler: the queue and the seed store live in NATS; the state of the URLs is kept
// in state. It loads the scope with the seeds that already exist from earlier runs.
func New(ctx context.Context, nc *nats.Conn, state CrawlState, cfg Config, opts ...Option) (*Crawler, error) {
	frontier, err := NewFrontier(ctx, nc)
	if err != nil {
		return nil, err
	}
	store, err := newSeedStore(ctx, nc)
	if err != nil {
		return nil, fmt.Errorf("seed bucket: %w", err)
	}
	c := &Crawler{
		cfg:      cfg,
		state:    state,
		frontier: frontier,
		fetcher:  NewFetcher(cfg.UserAgent),
		limiter:  NewHostLimiter(),
		seeds:    store,
		scope:    make(map[string]struct{}),
		hosts:    make(map[string]*hostState),
	}
	existing, err := store.list(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range existing {
		c.scope[s.Host] = struct{}{}
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// Option configures optional crawler settings.
type Option func(*Crawler)

// WithDocuments enables content processing: each HTML or Markdown page becomes a document, the index is
// queried to detect duplicates and changes, and new or changed documents are delivered to sink. sink may be nil.
func WithDocuments(index document.Index, sink document.Sink) Option {
	return func(c *Crawler) {
		c.index = index
		c.sink = sink
	}
}

// AddSeed adds a host to the scope and registers its URL as pending. The seed is stored before it is
// registered: if registration fails, the seed stays stored and is registered again on restart.
func (c *Crawler) AddSeed(ctx context.Context, raw string) (Seed, error) {
	u, err := Normalize(raw)
	if err != nil {
		return Seed{}, ErrInvalidSeed
	}
	seed := Seed{Host: u.Host, URL: u.String(), AddedAt: time.Now().UTC()}
	if err := c.seeds.create(ctx, seed); err != nil {
		return Seed{}, err
	}

	c.mu.Lock()
	c.scope[seed.Host] = struct{}{}
	c.mu.Unlock()

	if err := c.state.Discover(ctx, seed.URL, seed.Host, 0, "seed", time.Now()); err != nil {
		return seed, err
	}
	return seed, nil
}

// RemoveSeed removes a host from the scope. Its pending URLs move to skipped.
func (c *Crawler) RemoveSeed(ctx context.Context, host string) error {
	host = strings.ToLower(host)
	if err := c.seeds.delete(ctx, host); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.scope, host)
	c.mu.Unlock()
	return c.state.SkipHost(ctx, host)
}

// Progress returns the state of each seed, in the order of ListSeeds. A host with no activity appears
// with all its counters at zero.
func (c *Crawler) Progress(ctx context.Context) ([]HostSummary, error) {
	seeds, err := c.seeds.list(ctx)
	if err != nil {
		return nil, err
	}
	all, err := c.state.Summary(ctx)
	if err != nil {
		return nil, err
	}
	byHost := make(map[string]HostSummary, len(all))
	for _, h := range all {
		byHost[h.Host] = h
	}
	out := make([]HostSummary, 0, len(seeds))
	for _, seed := range seeds {
		h, ok := byHost[seed.Host]
		if !ok {
			h = HostSummary{Host: seed.Host, States: map[string]int{}}
		}
		out = append(out, h)
	}
	return out, nil
}

// ListSeeds returns the stored seeds.
func (c *Crawler) ListSeeds(ctx context.Context) ([]Seed, error) {
	return c.seeds.list(ctx)
}

// Run registers the seeds, dispatches due URLs and processes the queue until ctx ends.
func (c *Crawler) Run(ctx context.Context) error {
	seeds, err := c.seeds.list(ctx)
	if err != nil {
		return err
	}
	for _, s := range seeds {
		if err := c.state.Discover(ctx, s.URL, s.Host, 0, "seed", time.Now()); err != nil {
			return err
		}
	}

	go c.dispatchLoop(ctx)
	return c.frontier.Consume(ctx, c.cfg.Workers, c.handle)
}

// dispatchLoop is the scheduler: it recovers abandoned attempts and dispatches due URLs.
func (c *Crawler) dispatchLoop(ctx context.Context) {
	ticker := time.NewTicker(dispatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.dispatchOnce(ctx)
		}
	}
}

func (c *Crawler) dispatchOnce(ctx context.Context) {
	now := time.Now()
	if n, err := c.state.RecoverExpired(ctx, now); err != nil {
		logger.Default.Error("recovering abandoned attempts: ", err)
	} else if n > 0 {
		logger.Default.Warning(fmt.Sprintf("%d abandoned attempt(s) returned to the queue", n))
	}

	claimed, err := c.state.ClaimDue(ctx, now, c.cfg.Lease, c.cfg.DispatchBatch)
	if err != nil {
		logger.Default.Error("dispatching URLs: ", err)
		return
	}
	for _, r := range claimed {
		t := Task{URL: r.URL, Depth: r.Depth, Source: r.Source, Attempt: r.Attempts, Dispatch: r.DispatchID}
		// If publishing fails, the URL stays in_flight until its lease expires and is recovered automatically.
		if err := c.frontier.Publish(ctx, t); err != nil && ctx.Err() == nil {
			logger.Default.With("url", r.URL).Warning(fmt.Sprint("could not publish: ", err))
		}
	}
}

// handle processes a dispatched attempt. Download errors are results of the attempt (they are retried
// with backoff from the state); an error returned here only signals an infrastructure failure.
func (c *Crawler) handle(ctx context.Context, t Task) error {
	rec, err := c.state.Get(ctx, t.URL)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if rec.State != StateInFlight || rec.DispatchID != t.Dispatch {
		return nil // stale dispatch: it was already replaced or completed
	}

	out, err := c.process(ctx, rec)
	if err != nil {
		return err // only happens if ctx ends; the lease will recover the URL
	}
	if out.State == StateFailed && rec.Attempts >= c.cfg.MaxAttempts {
		out.State = StateDead
		out.NextRunAt = time.Time{}
	}
	if out.State == StateFailed {
		out.NextRunAt = time.Now().Add(Backoff(rec.Attempts))
	}

	err = c.state.Complete(ctx, rec.URL, rec.DispatchID, out)
	if errors.Is(err, ErrStaleAttempt) {
		return nil
	}
	return err
}

// process downloads the page of an attempt and returns its result.
func (c *Crawler) process(ctx context.Context, rec Record) (Outcome, error) {
	now := time.Now()
	skip := func(reason string) (Outcome, error) {
		return Outcome{State: StateSkipped, Reason: reason}, nil
	}
	fail := func(status int, reason string) (Outcome, error) {
		return Outcome{State: StateFailed, HTTPStatus: status, Reason: reason, FetchedAt: now}, nil
	}

	u, err := Normalize(rec.URL)
	if err != nil {
		return skip("invalid URL")
	}
	if !c.inScope(u.Host) {
		return skip("outside the crawl scope")
	}
	if c.excludedByQuery(u) {
		return skip("URL with query parameters excluded by configuration")
	}

	st := c.hostStateFor(u.Host)
	robots, err := c.robotsFor(ctx, u.Scheme, u.Host, st)
	if err != nil {
		if ctx.Err() != nil {
			return Outcome{}, ctx.Err()
		}
		return fail(0, "robots.txt: "+err.Error())
	}
	if !robots.Allowed(c.cfg.UserAgent, u.RequestURI()) {
		return skip("blocked by robots.txt")
	}
	if !c.reservePage(st) {
		return skip("host page limit reached in this run")
	}

	if err := c.limiter.Wait(ctx, u.Host, c.delayFor(robots)); err != nil {
		return Outcome{}, err
	}
	resp, err := c.fetcher.GetConditional(ctx, u.String(), rec.ETag, rec.LastModified)
	if err != nil {
		if ctx.Err() != nil {
			return Outcome{}, ctx.Err()
		}
		return fail(0, err.Error())
	}

	revisit := now.Add(c.revisitFor(ctx, u.Host))
	switch {
	case resp.StatusCode == 304:
		// Unchanged since the last visit. Only hosts that depend on JavaScript are rendered again.
		out := Outcome{State: StateDone, NextRunAt: revisit, HTTPStatus: 304, FetchedAt: now,
			ETag: rec.ETag, LastModified: rec.LastModified}
		rdoc, rlinks, ok, err := c.renderUnchanged(ctx, u, now)
		if err != nil {
			return Outcome{}, err
		}
		if !ok {
			return out, nil
		}
		return c.finish(ctx, u.String(), rec.Depth, out, rdoc, rlinks, true)
	case resp.StatusCode == 404 || resp.StatusCode == 410:
		// The page no longer exists: what was stored from it is deleted.
		if c.index != nil {
			reason, err := c.forgetDocument(ctx, u.String())
			if err != nil {
				return Outcome{}, err
			}
			if reason != "" {
				return fail(0, reason)
			}
		}
		return skip(fmt.Sprintf("HTTP %d", resp.StatusCode))
	case resp.StatusCode == 429 || resp.StatusCode >= 500:
		return fail(resp.StatusCode, fmt.Sprintf("HTTP %d", resp.StatusCode))
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return skip(fmt.Sprintf("HTTP %d", resp.StatusCode))
	}

	out := Outcome{State: StateDone, NextRunAt: revisit, HTTPStatus: resp.StatusCode, FetchedAt: now,
		ETag: resp.ETag, LastModified: resp.LastModified}
	if resp.URL.Host != u.Host {
		// A redirect to another host is processed as a new URL, with its own policy.
		return skip("redirected to another host: " + resp.URL.Host)
	}

	doc, links, hasDoc := extract(resp, now)
	doc, links, hasDoc, err = c.pageContent(ctx, u, resp, now, doc, links, hasDoc)
	if err != nil {
		return Outcome{}, err
	}
	return c.finish(ctx, u.String(), rec.Depth, out, doc, links, hasDoc)
}

// finish stores the document of an already downloaded page and registers its links. If the storage does
// not respond, it returns a recoverable failure: nothing is committed and the retry sends it again.
func (c *Crawler) finish(ctx context.Context, pageURL string, depth int, out Outcome, doc document.Document,
	links []string, hasDoc bool) (Outcome, error) {
	if hasDoc && c.index != nil {
		reason, err := c.saveDocument(ctx, doc, pageURL)
		if err != nil {
			return Outcome{}, err // database failure: the task is retried without losing anything
		}
		if reason != "" {
			return Outcome{State: StateFailed, Reason: reason, FetchedAt: out.FetchedAt}, nil
		}
	}
	for _, link := range links {
		if err := c.discover(ctx, link, depth+1, "link"); err != nil {
			return Outcome{}, err
		}
	}
	return out, nil
}

// saveDocument queries the index, sends the document if it is new or changed, and commits the version.
// Order matters: if sending fails, nothing is committed and the retry sends it again.
// It returns a recoverable failure reason (storage down) or an infrastructure error.
func (c *Crawler) saveDocument(ctx context.Context, doc document.Document, pageURL string) (string, error) {
	canonical := pageURL
	if cu, err := Normalize(doc.CanonicalURL); err == nil {
		canonical = cu.String()
	}
	doc.URL = pageURL
	doc.CanonicalURL = canonical
	doc.ID = document.IDFor(canonical)
	doc.Chunks = document.Chunks(doc, document.DefaultChunkBytes)

	rec, err := c.index.Lookup(ctx, doc)
	if err != nil {
		return "", err
	}
	doc.Version = rec.Version
	doc.DuplicateOf = rec.DuplicateOf
	// A new duplicate is not sent: storage only keeps the original. But if the URL already had a sent
	// version (version > 1) it must be updated, or the old content would remain.
	if rec.Changed && (rec.DuplicateOf == "" || rec.Version > 1) && c.sink != nil {
		if err := c.sink.Put(ctx, doc); err != nil {
			return "storage: " + err.Error(), nil
		}
	}
	if err := c.index.Commit(ctx, doc, rec); err != nil {
		return "", err
	}
	return "", nil
}

// forgetDocument deletes from storage and from the index the documents of a URL that no longer exists.
// Order matters: storage is deleted first, then the index. If something fails midway, the index still
// points at the document and the retry attempts the deletion again.
// It returns a recoverable failure reason (storage down) or an infrastructure error.
func (c *Crawler) forgetDocument(ctx context.Context, pageURL string) (string, error) {
	ids, err := c.index.Find(ctx, pageURL)
	if err != nil {
		return "", err
	}
	for _, id := range ids {
		if c.sink != nil {
			if err := c.sink.Delete(ctx, id); err != nil {
				return "storage: " + err.Error(), nil
			}
		}
		if err := c.index.Remove(ctx, id); err != nil {
			return "", err
		}
	}
	return "", nil
}

// extract returns the links of an HTML or Markdown response and, if the content could be converted,
// the document. Other content types return nothing.
func extract(resp *Response, now time.Time) (doc document.Document, links []string, hasDoc bool) {
	switch {
	case isMarkdown(resp.ContentType):
		return document.FromMarkdown(resp.URL, resp.Body, now), document.MarkdownLinks(resp.URL, resp.Body), true
	case isHTML(resp.ContentType):
		links = ExtractLinks(resp.URL, bytes.NewReader(resp.Body))
		doc, err := document.FromHTML(resp.URL, bytes.NewReader(resp.Body), now)
		return doc, links, err == nil
	}
	return document.Document{}, nil, false
}

// discover registers raw as pending if it is within the scope and the maximum depth.
// Invalid or out-of-scope links are ignored without an error.
func (c *Crawler) discover(ctx context.Context, raw string, depth int, source string) error {
	if depth > c.cfg.MaxDepth {
		return nil
	}
	u, err := Normalize(raw)
	if err != nil || !c.inScope(u.Host) || c.excludedByQuery(u) {
		return nil
	}
	return c.state.Discover(ctx, u.String(), u.Host, depth, source, time.Now())
}

// robotsFor returns the robots.txt of host. The first time it downloads it and, along the way, registers its sitemaps.
func (c *Crawler) robotsFor(ctx context.Context, scheme, host string, st *hostState) (*Robots, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.robots != nil {
		return st.robots, nil
	}

	if err := c.limiter.Wait(ctx, host, c.cfg.DelayPerHost); err != nil {
		return nil, err
	}
	resp, err := c.fetcher.Get(ctx, scheme+"://"+host+"/robots.txt")
	if err != nil {
		return nil, err
	}

	var r *Robots
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		r = ParseRobots(string(resp.Body))
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		r = ParseRobots("") // no robots.txt: everything is allowed
	default:
		r = DisallowAll() // server error: as a precaution the host is not crawled
	}
	st.robots = r

	c.discoverSitemaps(ctx, scheme, host, r)
	return r, nil
}

// discoverSitemaps reads the sitemaps from robots.txt (or /sitemap.xml) and registers their pages at depth 0.
func (c *Crawler) discoverSitemaps(ctx context.Context, scheme, host string, r *Robots) {
	queue := r.Sitemaps
	if len(queue) == 0 {
		queue = []string{scheme + "://" + host + "/sitemap.xml"}
	}

	seen := make(map[string]bool)
	for len(queue) > 0 && len(seen) < maxSitemapDocs {
		raw := queue[0]
		queue = queue[1:]
		if seen[raw] {
			continue
		}
		seen[raw] = true

		if err := c.limiter.Wait(ctx, host, c.cfg.DelayPerHost); err != nil {
			return
		}
		resp, err := c.fetcher.Get(ctx, raw)
		if err != nil || resp.StatusCode/100 != 2 {
			continue
		}
		pages, children, err := ParseSitemap(bytes.NewReader(resp.Body))
		if err != nil {
			logger.Default.With("sitemap", raw).Warning(fmt.Sprint("invalid sitemap: ", err))
			continue
		}
		queue = append(queue, children...)
		for _, p := range pages {
			if err := c.discover(ctx, p, 0, "sitemap"); err != nil {
				logger.Default.With("sitemap", raw).Warning(fmt.Sprint("could not register: ", err))
				return
			}
		}
	}
}

// reservePage counts one more page for the host and reports whether it still fits within the run's limit.
func (c *Crawler) reservePage(st *hostState) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg.MaxPagesPerHost > 0 && st.pages >= c.cfg.MaxPagesPerHost {
		return false
	}
	st.pages++
	return true
}

// delayFor returns the wait between requests: the configured delay or robots.txt Crawl-delay, whichever is greater.
func (c *Crawler) delayFor(r *Robots) time.Duration {
	d := c.cfg.DelayPerHost
	if cd := r.CrawlDelay(c.cfg.UserAgent); cd > d {
		d = cd
	}
	return d
}

func (c *Crawler) hostStateFor(host string) *hostState {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, ok := c.hosts[host]
	if !ok {
		st = &hostState{}
		c.hosts[host] = st
	}
	return st
}

func (c *Crawler) inScope(host string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.scope[host]
	return ok
}

func isHTML(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && (mt == "text/html" || mt == "application/xhtml+xml")
}

func isMarkdown(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && (mt == "text/markdown" || mt == "text/x-markdown")
}
