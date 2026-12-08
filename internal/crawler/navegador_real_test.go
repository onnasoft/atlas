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

// Esta prueba levanta el browser-worker real (Node + Chromium) contra el NATS de la prueba y verifica
// que el rastreador recibe el contenido que solo existe después de ejecutar JavaScript.
// Necesita node, un Chrome (ATLAS_BROWSER_EXECUTABLE o /usr/bin/google-chrome) y la base de pruebas.
func TestRastreoConNavegadorRealRenderizaJavaScript(t *testing.T) {
	if testing.Short() {
		t.Skip("prueba lenta: usa Chromium real")
	}
	chrome := os.Getenv("ATLAS_BROWSER_EXECUTABLE")
	if chrome == "" {
		chrome = "/usr/bin/google-chrome"
	}
	if _, err := os.Stat(chrome); err != nil {
		t.Skipf("no hay Chrome en %s", chrome)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no hay node en el PATH")
	}
	script, err := filepath.Abs("../../browser-worker/src/index.ts")
	if err != nil {
		t.Fatal(err)
	}

	// La página solo tiene texto después de ejecutar su script.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			return
		case "/app":
			page(w, `<div id="app"></div><script>document.getElementById('app').innerHTML =
				'<main><h1>Catálogo generado en el navegador</h1><p>'+ 'Este párrafo solo existe tras ejecutar JavaScript. '.repeat(6) +'</p></main>';</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	nc := natstest.Conn(t)
	const subject = "atlas.browser.render"

	// El worker real. Permite destinos privados porque la página de prueba está en 127.0.0.1.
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
	esperarHasta(t, func() bool { return strings.Contains(salida.String(), "escuchando") }, "el worker no arrancó: "+salida.String())

	pool := storetest.Pool(t)
	sink := newSumidero()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	nav := browser.NewClient(nc, subject, 45*time.Second)
	c, err := crawler.New(ctx, nc, store.NewCrawlState(pool), configPrueba(),
		crawler.WithDocuments(store.NewDocuments(pool), sink),
		crawler.WithBrowser(nav, store.NewHostRenders(pool), 1, time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/app"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	esperarHasta(t, func() bool { return sink.urls()[srv.URL+"/app"] }, "no llegó el documento renderizado; worker: "+salida.String())
	cancel()

	got := contenidoDe(t, sink, srv.URL+"/app")
	if !strings.Contains(got, "Catálogo generado en el navegador") {
		t.Errorf("el contenido debe venir de JavaScript, no del HTML original: %q", got)
	}
	if !strings.Contains(salida.String(), "ok "+srv.URL+"/app") {
		t.Errorf("el worker no registró el render: %s", salida.String())
	}
}

// esperarHasta comprueba cond hasta 60 segundos.
func esperarHasta(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal(msg)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// safeBuf es un buffer seguro para escribirse desde el proceso del worker.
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
