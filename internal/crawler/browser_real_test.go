package crawler_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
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

// This test starts the real browser-worker (Node + Chromium) against the test NATS and verifies
// that the crawler receives content that only exists after running JavaScript.
// It needs node, a Chrome (ATLAS_BROWSER_EXECUTABLE or /usr/bin/google-chrome) and the test database.
func TestCrawlWithRealBrowserRendersJavaScript(t *testing.T) {
	if testing.Short() {
		t.Skip("prueba lenta: usa Chromium real")
	}
	chrome := os.Getenv("ATLAS_BROWSER_EXECUTABLE")
	if chrome == "" {
		chrome = "/usr/bin/google-chrome"
	}
	if _, err := os.Stat(chrome); err != nil {
		t.Skipf("no Chrome in %s", chrome)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node in PATH")
	}
	script, err := filepath.Abs("../../browser-worker/src/index.ts")
	if err != nil {
		t.Fatal(err)
	}

	// The page only has text after running its script.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			return
		case "/app":
			page(w, `<div id="app"></div><script>document.getElementById('app').innerHTML =
				'<main><h1>Catalog generated in the browser</h1><p>'+ 'This paragraph only exists after running JavaScript. '.repeat(6) +'</p></main>';</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	nc := natstest.Conn(t)
	const subject = "atlas.browser.render"

	// The real worker. It allows private targets because the test page is on 127.0.0.1.
	var salida safeBuf
	cmd := exec.CommandContext(t.Context(), node, script)
	cmd.Dir = filepath.Dir(filepath.Dir(script))
	cmd.Env = append(os.Environ(),
		"ATLAS_BROWSER_NATS_URL="+nc.ConnectedUrl(),
		"ATLAS_BROWSER_SUBJECT="+subject,
		"ATLAS_BROWSER_EXECUTABLE="+chrome,
		"ATLAS_BROWSER_ALLOW_PRIVATE=1",
	)
	cmd.Stdout = &salida
	cmd.Stderr = &salida
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	waitUntil(t, func() bool { return strings.Contains(salida.String(), "listening") }, "the worker did not start: "+salida.String())

	pool := storetest.Pool(t)
	sink := newSink()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	nav := browser.NewClient(nc, subject, 45*time.Second)
	c, err := crawler.New(ctx, nc, store.NewCrawlState(pool), testConfig(),
		crawler.WithDocuments(store.NewDocuments(pool), sink),
		crawler.WithBrowser(nav, store.NewHostRenders(pool), 1, time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/app"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	waitUntil(t, func() bool { return sink.urls()[srv.URL+"/app"] }, "the rendered document did not arrive; worker: "+salida.String())
	cancel()

	got := contentOf(t, sink, srv.URL+"/app")
	if !strings.Contains(got, "Catalog generated in the browser") {
		t.Errorf("the content must come from JavaScript, not from the original HTML: %q", got)
	}
	if !strings.Contains(salida.String(), "ok "+srv.URL+"/app") {
		t.Errorf("the worker did not log the render: %s", salida.String())
	}
}

// waitUntil checks cond for up to 60 seconds.
func waitUntil(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal(msg)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// safeBuf is a buffer safe to write to from the worker process.
type safeBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
