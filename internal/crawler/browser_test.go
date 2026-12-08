package crawler_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/browser"
	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/natstest"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

// fakeRenderer is a test browser: it returns the HTML the test assigns to each path, or an error.
type fakeRenderer struct {
	mu      sync.Mutex
	paginas map[string]string // ruta → cuerpo renderizado
	err     error
	llamado []string
}

func (r *fakeRenderer) Render(_ context.Context, rawURL string) (browser.Rendered, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.llamado = append(r.llamado, rawURL)
	if r.err != nil {
		return browser.Rendered{}, r.err
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return browser.Rendered{}, err
	}
	path := u.Path
	return browser.Rendered{URL: rawURL, Status: 200, HTML: "<html><body>" + r.paginas[path] + "</body></html>"}, nil
}

func (r *fakeRenderer) requested() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.llamado...)
}

// modesMemory is an in-memory decision store.
type modesMemory struct {
	mu sync.Mutex
	m  map[string]crawler.HostRender
}

func (m *modesMemory) Get(_ context.Context, host string) (crawler.HostRender, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.m[host], nil
}

func (m *modesMemory) Save(_ context.Context, host string, hr crawler.HostRender) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[string]crawler.HostRender{}
	}
	m.m[host] = hr
	return nil
}

// sitePages serves robots.txt and the given pages (path → HTML body). Unlisted paths return 404.
func sitePages(t *testing.T, paginas map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			return
		}
		body, ok := paginas[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		page(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// otherLongText differs from longText: if it were equal, the crawler would treat it as a duplicate.
var otherLongText = "<main><h1>Another page</h1><p>" + strings.Repeat("Content that is different and only exists on this path. ", 12) + "</p></main>"

var longText = "<main><h1>Page with static text</h1><p>" + strings.Repeat("Text the server delivers in the HTML. ", 12) + "</p></main>"

// start creates a crawler with test stores and runs it on the given seed.
func start(t *testing.T, seed string, cfg crawler.Config, r browser.Renderer, modos crawler.HostRenders,
	probes int, sink *sink) (cancel func(), state crawler.CrawlState) {
	t.Helper()
	nc := natstest.Conn(t)
	pool := storetest.Pool(t)
	state = store.NewCrawlState(pool)
	ctx, cancelFn := context.WithCancel(t.Context())
	c, err := crawler.New(ctx, nc, state, cfg,
		crawler.WithDocuments(store.NewDocuments(pool), sink),
		crawler.WithBrowser(r, modos, probes, time.Hour))
	if err != nil {
		cancelFn()
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, seed); err != nil {
		cancelFn()
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()
	return cancelFn, state
}

// oneWorker is the test configuration with a single worker: the order of visits is deterministic.
func oneWorker() crawler.Config {
	cfg := testConfig()
	cfg.Workers = 1
	return cfg
}

func TestCrawlJSHostRendersEverything(t *testing.T) {
	srv := sitePages(t, map[string]string{
		"/spa":  `<div id="app"></div><a href="/rich">rich</a>`,
		"/rich": longText,
	})
	nav := &fakeRenderer{paginas: map[string]string{
		"/spa":  `<main><h1>JavaScript content</h1><p>` + strings.Repeat("Text created by the script. ", 10) + `</p><a href="/rich">rich</a></main>`,
		"/rich": longText,
	}}
	modos := &modesMemory{}
	sink := newSink()
	cancel, _ := start(t, srv.URL+"/spa", oneWorker(), nav, modos, 1, sink)
	defer cancel()

	waitDocument(t, sink, srv.URL+"/rich")
	cancel()

	if got := contentOf(t, sink, srv.URL+"/spa"); !strings.Contains(got, "JavaScript content") {
		t.Errorf("the /spa document must come from the rendered HTML: %q", got)
	}
	for host, hr := range modos.m {
		if hr.Mode != "js" {
			t.Errorf("host %s decided as %q; want js", host, hr.Mode)
		}
	}
	if len(modos.m) != 1 {
		t.Errorf("there must be a host decision: %+v", modos.m)
	}
	if n := len(nav.requested()); n != 2 {
		t.Errorf("with the host in js all pages are rendered: requested %v", nav.requested())
	}
}

func TestCrawlStaticHostDoesNotRequestBrowserAgain(t *testing.T) {
	srv := sitePages(t, map[string]string{
		"/static": longText + `<a href="/other">otra</a>`,
		"/other":  otherLongText,
	})
	nav := &fakeRenderer{paginas: map[string]string{
		"/static": longText + `<a href="/other">otra</a>`,
		"/other":  otherLongText,
	}}
	modos := &modesMemory{}
	sink := newSink()
	cancel, _ := start(t, srv.URL+"/static", oneWorker(), nav, modos, 1, sink)
	defer cancel()

	waitDocument(t, sink, srv.URL+"/other")
	cancel()

	if n := len(nav.requested()); n != 1 {
		t.Errorf("after deciding static there must be only one observation: requested %v", nav.requested())
	}
	for host, hr := range modos.m {
		if hr.Mode != "static" {
			t.Errorf("host %s decided as %q; want static", host, hr.Mode)
		}
	}
}

func TestCrawlWithoutBrowserDecidesNothing(t *testing.T) {
	srv := sitePages(t, map[string]string{"/spa": `<div id="app"></div>`})
	nav := &fakeRenderer{err: fmt.Errorf("browser: timeout: the page took too long")}
	modos := &modesMemory{}
	sink := newSink()
	cancel, _ := start(t, srv.URL+"/spa", oneWorker(), nav, modos, 1, sink)
	defer cancel()

	waitDocument(t, sink, srv.URL+"/spa")
	cancel()

	if len(nav.requested()) == 0 {
		t.Error("the browser should have been tried")
	}
	if len(modos.m) != 0 {
		t.Errorf("a browser failure is not a sample: stored %+v", modos.m)
	}
}

func TestCrawlRevisitRendersEvenIfServerSaysUnchanged(t *testing.T) {
	const etag = `"v1"`
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			return
		case "/app":
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			page(w, `<div id="app"></div>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	nav := &fakeRenderer{paginas: map[string]string{
		"/app": `<main><p>` + strings.Repeat("Content generated by JavaScript on every visit. ", 8) + `</p></main>`,
	}}
	cfg := oneWorker()
	cfg.RevisitInterval = 200 * time.Millisecond
	modos := &modesMemory{}
	sink := newSink()
	cancel, state := start(t, srv.URL+"/app", cfg, nav, modos, 1, sink)
	defer cancel()

	deadline := time.Now().Add(20 * time.Second)
	for {
		rec, err := state.Get(t.Context(), srv.URL+"/app")
		if err == nil && rec.LastStatus == 304 && len(nav.requested()) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("there was no 304 revisit with render; renders: %v", nav.requested())
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()

	if got := contentOf(t, sink, srv.URL+"/app"); !strings.Contains(got, "Content generated by JavaScript") {
		t.Errorf("the document must keep the rendered content: %q", got)
	}
}

// waitDocument waits until the sink has the document for the URL.
func waitDocument(t *testing.T, sink *sink, url string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !sink.urls()[url] {
		if time.Now().After(deadline) {
			t.Fatalf("document %s did not arrive; delivered: %v", url, sink.urls())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// contentOf returns the content delivered for the URL.
func contentOf(t *testing.T, sink *sink, url string) string {
	t.Helper()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	for _, d := range sink.docs {
		if d.URL == url {
			return d.Content
		}
	}
	t.Fatalf("document %s not found", url)
	return ""
}
