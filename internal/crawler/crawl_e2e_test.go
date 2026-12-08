package crawler_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/natstest"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

// site is a test server with robots.txt, a sitemap and pages linked to each other.
func site(t *testing.T) (*httptest.Server, *visits) {
	t.Helper()
	v := &visits{counts: make(map[string]int)}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.record(r.URL.Path)
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprintf(w, "User-agent: *\nDisallow: /privado/\nSitemap: %s/sitemap.xml\n", srv.URL)
		case "/sitemap.xml":
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprintf(w, `<urlset><url><loc>%s/a</loc></url><url><loc>%s/privado/x</loc></url></urlset>`, srv.URL, srv.URL)
		case "/":
			page(w, `<a href="/a">a</a><a href="/b">b</a><a href="/privado/secreto">s</a>
				<a href="http://other.invalid/x">external</a><a href="mailto:x@y.z">mail</a>`)
		case "/a":
			page(w, `<a href="/b">b</a><a href="/c#seccion">c</a>`)
		case "/b":
			page(w, `<a href="/">inicio</a><a href="/a">a</a>`)
		case "/c":
			page(w, `<p>no links</p>`)
		case "/privado/secreto", "/privado/x":
			page(w, `<p>should not be seen</p>`)
		case "/roto":
			w.WriteHeader(http.StatusNotFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, v
}

func page(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, "<html><body>%s</body></html>", body)
}

type visits struct {
	mu     sync.Mutex
	counts map[string]int
}

func (v *visits) record(path string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.counts[path]++
}

func (v *visits) snapshot() map[string]int {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make(map[string]int, len(v.counts))
	for k, n := range v.counts {
		out[k] = n
	}
	return out
}

func testConfig() crawler.Config {
	return crawler.Config{
		UserAgent:       "AtlasTest/1.0",
		MaxDepth:        5,
		MaxPagesPerHost: 100,
		DelayPerHost:    0,
		Workers:         2,
		RevisitInterval: time.Hour,
		MaxAttempts:     3,
		Lease:           time.Minute,
		DispatchBatch:   50,
	}
}

func TestCrawlEndToEnd(t *testing.T) {
	srv, v := site(t)
	nc := natstest.Conn(t)
	state := store.NewCrawlState(storetest.Pool(t))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	c, err := crawler.New(ctx, nc, state, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	expected := []string{"/", "/a", "/b", "/c"}
	deadline := time.Now().Add(20 * time.Second)
	for !allPaths(v.snapshot(), expected) {
		if time.Now().After(deadline) {
			t.Fatalf("not all pages were visited; visits: %v", v.snapshot())
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	cancel()

	counts := v.snapshot()
	for path := range counts {
		if strings.HasPrefix(path, "/privado") {
			t.Errorf("robots.txt was not respected: %s was requested", path)
		}
	}
	for _, path := range expected {
		if counts[path] != 1 {
			t.Errorf("%s was requested %d times; want 1 (deduplication)", path, counts[path])
		}
	}

	rec, err := state.Get(context.Background(), srv.URL+"/a")
	if err != nil {
		t.Fatal(err)
	}
	if rec.State != crawler.StateDone {
		t.Errorf("estado de /a = %+v", rec)
	}
	if rec.NextRunAt.Before(time.Now().Add(30 * time.Minute)) {
		t.Errorf("the revisit of /a must be scheduled one hour from now, it is %v", rec.NextRunAt)
	}
}

func TestCrawlRetriesWithBackoff(t *testing.T) {
	// A 500 leaves the URL in failed with backoff; it is not retried immediately.
	var mu sync.Mutex
	pedidos := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			return
		}
		mu.Lock()
		pedidos++
		mu.Unlock()
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	nc := natstest.Conn(t)
	state := store.NewCrawlState(storetest.Pool(t))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	cfg := testConfig()
	cfg.MaxAttempts = 2
	c, err := crawler.New(ctx, nc, state, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/roto"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	// Retries back off for 30 s; this test only checks the first failure.
	deadline := time.Now().Add(15 * time.Second)
	for {
		rec, err := state.Get(context.Background(), srv.URL+"/roto")
		if err == nil && rec.State == crawler.StateFailed && rec.Attempts == 1 {
			if rec.LastStatus != 500 || rec.NextRunAt.Before(time.Now().Add(20*time.Second)) {
				t.Errorf("after the first failure: %+v", rec)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the URL did not move to failed; last state: %+v (err %v)", rec, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestSeedsLifecycle(t *testing.T) {
	nc := natstest.Conn(t)
	ctx := t.Context()
	state := store.NewCrawlState(storetest.Pool(t))
	c, err := crawler.New(ctx, nc, state, testConfig())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.AddSeed(ctx, "ftp://no-http.org/"); err != crawler.ErrInvalidSeed {
		t.Errorf("invalid URL: err = %v, want ErrInvalidSeed", err)
	}
	seed, err := c.AddSeed(ctx, "https://Docs.Example.com:443/guia/")
	if err != nil {
		t.Fatal(err)
	}
	if seed.Host != "docs.example.com" || seed.URL != "https://docs.example.com/guia/" {
		t.Errorf("semilla = %+v", seed)
	}
	if _, err := c.AddSeed(ctx, "https://docs.example.com/other"); err != crawler.ErrSeedExists {
		t.Errorf("repeated host: err = %v, want ErrSeedExists", err)
	}

	// Seeds survive a new crawler connected to the same NATS and the same database.
	c2, err := crawler.New(ctx, nc, state, testConfig())
	if err != nil {
		t.Fatal(err)
	}
	lista, err := c2.ListSeeds(ctx)
	if err != nil || len(lista) != 1 {
		t.Errorf("tras reiniciar, ListSeeds = %v, %v", lista, err)
	}

	if err := c.RemoveSeed(ctx, "docs.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveSeed(ctx, "docs.example.com"); err != crawler.ErrSeedNotFound {
		t.Errorf("removing twice: err = %v, want ErrSeedNotFound", err)
	}
	lista, err = c.ListSeeds(ctx)
	if err != nil || len(lista) != 0 {
		t.Errorf("ListSeeds = %v, %v; want empty", lista, err)
	}
}

func allPaths(counts map[string]int, paths []string) bool {
	for _, p := range paths {
		if counts[p] == 0 {
			return false
		}
	}
	return true
}

// sink stores the documents the crawler delivers to storage, by ID.
type sink struct {
	mu       sync.Mutex
	docs     map[string]document.Document
	borrados []string
}

func newSink() *sink {
	return &sink{docs: map[string]document.Document{}}
}

func (s *sink) Put(_ context.Context, d document.Document) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.docs[d.ID] = d
	return nil
}

func (s *sink) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.docs, id)
	s.borrados = append(s.borrados, id)
	return nil
}

func (s *sink) urls() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]bool{}
	for _, d := range s.docs {
		out[d.CanonicalURL] = true
	}
	return out
}

func (s *sink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.docs)
}

func (s *sink) wasDeleted(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.borrados {
		if b == id {
			return true
		}
	}
	return false
}

func TestCrawlDeletesDocumentWhenPageDisappears(t *testing.T) {
	var desaparecida atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/robots.txt":
		case r.URL.Path == "/efimera" && desaparecida.Load():
			http.NotFound(w, r)
		case r.URL.Path == "/efimera":
			page(w, `<main><h1>Temporary page</h1><p>It exists for now.</p></main>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	nc := natstest.Conn(t)
	pool := storetest.Pool(t)
	state := store.NewCrawlState(pool)
	index := store.NewDocuments(pool)
	sink := newSink()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	cfg := testConfig()
	cfg.RevisitInterval = 50 * time.Millisecond // revisit soon to see the 404
	c, err := crawler.New(ctx, nc, state, cfg, crawler.WithDocuments(index, sink))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/efimera"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	id := document.IDFor(srv.URL + "/efimera")
	waitFor(t, "documento guardado", func() bool { return sink.count() == 1 })

	desaparecida.Store(true)
	waitFor(t, "document deleted from storage", func() bool { return sink.wasDeleted(id) })

	ids, err := index.Find(context.Background(), srv.URL+"/efimera")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Errorf("the index still has the document: %v", ids)
	}
	if rec, err := state.Get(context.Background(), srv.URL+"/efimera"); err != nil || rec.State != crawler.StateSkipped {
		t.Errorf("the URL must be skipped after the 404: %+v, %v", rec, err)
	}
}

// waitFor checks cond until it holds or 20 seconds pass.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for: %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestCrawlProcessesContentAndDetectsDuplicates(t *testing.T) {
	const content = `<main><h1>Shared guide</h1><p>This text appears on two pages.</p></main>`
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			return
		case "/doc":
			page(w, `<nav><a href="/copy">Copy</a><a href="/md">Markdown</a></nav>`+content)
		case "/copy":
			page(w, `<nav>A different navigation</nav>`+content) // same main content
		case "/md":
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			fmt.Fprint(w, "# Markdown document\n\nText in *Markdown* from the server.")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	nc := natstest.Conn(t)
	pool := storetest.Pool(t)
	state := store.NewCrawlState(pool)
	index := store.NewDocuments(pool)
	sink := newSink()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	c, err := crawler.New(ctx, nc, state, testConfig(), crawler.WithDocuments(index, sink))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/doc"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	deadline := time.Now().Add(20 * time.Second)
	for {
		copia, err := state.Get(ctx, srv.URL+"/copy")
		md, _ := state.Get(ctx, srv.URL+"/md")
		if err == nil && copia.State == crawler.StateDone && md.State == crawler.StateDone && sink.urls()[srv.URL+"/md"] {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not everything was processed; delivered: %v", sink.urls())
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()

	entregados := sink.urls()
	if !entregados[srv.URL+"/doc"] || !entregados[srv.URL+"/md"] {
		t.Errorf("faltan documentos entregados: %v", entregados)
	}
	if entregados[srv.URL+"/copy"] {
		t.Error("a duplicate copy must not be delivered to storage")
	}

	original := document.IDFor(srv.URL + "/doc")
	var dup string
	if err := pool.QueryRow(context.Background(),
		`SELECT duplicate_of FROM documents WHERE id = $1`, document.IDFor(srv.URL+"/copy")).Scan(&dup); err != nil {
		t.Fatal(err)
	}
	if dup != original {
		t.Errorf("the copy must point to the original %s; duplicate_of = %q", original, dup)
	}
}
