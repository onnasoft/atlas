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

// renderFalso es un navegador de prueba: devuelve el HTML que la prueba asigna a cada ruta, o un error.
type renderFalso struct {
	mu      sync.Mutex
	paginas map[string]string // ruta → cuerpo renderizado
	err     error
	llamado []string
}

func (r *renderFalso) Render(_ context.Context, rawURL string) (browser.Rendered, error) {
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

func (r *renderFalso) pidas() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.llamado...)
}

// modosMemoria es un almacén de decisiones en memoria.
type modosMemoria struct {
	mu sync.Mutex
	m  map[string]crawler.HostRender
}

func (m *modosMemoria) Get(_ context.Context, host string) (crawler.HostRender, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.m[host], nil
}

func (m *modosMemoria) Save(_ context.Context, host string, hr crawler.HostRender) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[string]crawler.HostRender{}
	}
	m.m[host] = hr
	return nil
}

// sitioPaginas sirve robots.txt y las páginas dadas (ruta → cuerpo HTML). Las rutas no listadas dan 404.
func sitioPaginas(t *testing.T, paginas map[string]string) *httptest.Server {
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

// otroTextoLargo es distinto de textoLargo: si fuera igual, el crawler lo tomaría por duplicado.
var otroTextoLargo = "<main><h1>Otra página</h1><p>" + strings.Repeat("Contenido distinto que solo está en esta ruta. ", 12) + "</p></main>"

var textoLargo = "<main><h1>Página con texto estático</h1><p>" + strings.Repeat("Texto que el servidor entrega en el HTML. ", 12) + "</p></main>"

// arrancar crea un rastreador con almacenes de prueba y lo pone a correr sobre la semilla dada.
func arrancar(t *testing.T, seed string, cfg crawler.Config, r browser.Renderer, modos crawler.HostRenders,
	probes int, sink *sumidero) (cancel func(), state crawler.CrawlState) {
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

// unUnHilo es la configuración de pruebas con un solo worker: el orden de visitas es determinista.
func unUnHilo() crawler.Config {
	cfg := configPrueba()
	cfg.Workers = 1
	return cfg
}

func TestRastreoHostQueDependeDeJavaScriptRenderizaTodo(t *testing.T) {
	srv := sitioPaginas(t, map[string]string{
		"/spa":  `<div id="app"></div><a href="/rico">rico</a>`,
		"/rico": textoLargo,
	})
	nav := &renderFalso{paginas: map[string]string{
		"/spa":  `<main><h1>Contenido de JavaScript</h1><p>` + strings.Repeat("Texto creado por el script. ", 10) + `</p><a href="/rico">rico</a></main>`,
		"/rico": textoLargo,
	}}
	modos := &modosMemoria{}
	sink := newSumidero()
	cancel, _ := arrancar(t, srv.URL+"/spa", unUnHilo(), nav, modos, 1, sink)
	defer cancel()

	esperarDocumento(t, sink, srv.URL+"/rico")
	cancel()

	if got := contenidoDe(t, sink, srv.URL+"/spa"); !strings.Contains(got, "Contenido de JavaScript") {
		t.Errorf("el documento de /spa debe venir del HTML renderizado: %q", got)
	}
	for host, hr := range modos.m {
		if hr.Mode != "js" {
			t.Errorf("host %s decidido como %q; quiero js", host, hr.Mode)
		}
	}
	if len(modos.m) != 1 {
		t.Errorf("debe haber una decisión de host: %+v", modos.m)
	}
	if n := len(nav.pidas()); n != 2 {
		t.Errorf("con el host en js se renderizan todas las páginas: pidió %v", nav.pidas())
	}
}

func TestRastreoHostEstaticoNoVuelveAPedirElNavegador(t *testing.T) {
	srv := sitioPaginas(t, map[string]string{
		"/estatica": textoLargo + `<a href="/otra">otra</a>`,
		"/otra":     otroTextoLargo,
	})
	nav := &renderFalso{paginas: map[string]string{
		"/estatica": textoLargo + `<a href="/otra">otra</a>`,
		"/otra":     otroTextoLargo,
	}}
	modos := &modosMemoria{}
	sink := newSumidero()
	cancel, _ := arrancar(t, srv.URL+"/estatica", unUnHilo(), nav, modos, 1, sink)
	defer cancel()

	esperarDocumento(t, sink, srv.URL+"/otra")
	cancel()

	if n := len(nav.pidas()); n != 1 {
		t.Errorf("tras decidir static solo debe haber una observación: pidió %v", nav.pidas())
	}
	for host, hr := range modos.m {
		if hr.Mode != "static" {
			t.Errorf("host %s decidido como %q; quiero static", host, hr.Mode)
		}
	}
}

func TestRastreoSinNavegadorNoDecideNada(t *testing.T) {
	srv := sitioPaginas(t, map[string]string{"/spa": `<div id="app"></div>`})
	nav := &renderFalso{err: fmt.Errorf("navegador: timeout: la página tardó demasiado")}
	modos := &modosMemoria{}
	sink := newSumidero()
	cancel, _ := arrancar(t, srv.URL+"/spa", unUnHilo(), nav, modos, 1, sink)
	defer cancel()

	esperarDocumento(t, sink, srv.URL+"/spa")
	cancel()

	if len(nav.pidas()) == 0 {
		t.Error("el navegador debió intentarse")
	}
	if len(modos.m) != 0 {
		t.Errorf("un fallo del navegador no es una muestra: se guardó %+v", modos.m)
	}
}

func TestRastreoRevisitaRenderizaAunqueElServidorDigaNoCambio(t *testing.T) {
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

	nav := &renderFalso{paginas: map[string]string{
		"/app": `<main><p>` + strings.Repeat("Contenido generado por JavaScript en cada visita. ", 8) + `</p></main>`,
	}}
	cfg := unUnHilo()
	cfg.RevisitInterval = 200 * time.Millisecond
	modos := &modosMemoria{}
	sink := newSumidero()
	cancel, state := arrancar(t, srv.URL+"/app", cfg, nav, modos, 1, sink)
	defer cancel()

	deadline := time.Now().Add(20 * time.Second)
	for {
		rec, err := state.Get(t.Context(), srv.URL+"/app")
		if err == nil && rec.LastStatus == 304 && len(nav.pidas()) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no hubo revisita 304 con render; renders: %v", nav.pidas())
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()

	if got := contenidoDe(t, sink, srv.URL+"/app"); !strings.Contains(got, "Contenido generado por JavaScript") {
		t.Errorf("el documento debe conservar el contenido renderizado: %q", got)
	}
}

// esperarDocumento espera hasta que el sumidero tenga el documento de la URL.
func esperarDocumento(t *testing.T, sink *sumidero, url string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !sink.urls()[url] {
		if time.Now().After(deadline) {
			t.Fatalf("no llegó el documento %s; entregados: %v", url, sink.urls())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// contenidoDe devuelve el contenido entregado para la URL.
func contenidoDe(t *testing.T, sink *sumidero, url string) string {
	t.Helper()
	sink.mu.Lock()
	defer sink.mu.Unlock()
	for _, d := range sink.docs {
		if d.URL == url {
			return d.Content
		}
	}
	t.Fatalf("documento %s no encontrado", url)
	return ""
}
