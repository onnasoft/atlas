package crawler_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/natstest"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

// sitio es un servidor de prueba con robots.txt, un sitemap y páginas enlazadas entre sí.
func sitio(t *testing.T) (*httptest.Server, *visitas) {
	t.Helper()
	v := &visitas{conteo: make(map[string]int)}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.registrar(r.URL.Path)
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprintf(w, "User-agent: *\nDisallow: /privado/\nSitemap: %s/sitemap.xml\n", srv.URL)
		case "/sitemap.xml":
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprintf(w, `<urlset><url><loc>%s/a</loc></url><url><loc>%s/privado/x</loc></url></urlset>`, srv.URL, srv.URL)
		case "/":
			page(w, `<a href="/a">a</a><a href="/b">b</a><a href="/privado/secreto">s</a>
				<a href="http://otro.invalid/x">externo</a><a href="mailto:x@y.z">correo</a>`)
		case "/a":
			page(w, `<a href="/b">b</a><a href="/c#seccion">c</a>`)
		case "/b":
			page(w, `<a href="/">inicio</a><a href="/a">a</a>`)
		case "/c":
			page(w, `<p>sin enlaces</p>`)
		case "/privado/secreto", "/privado/x":
			page(w, `<p>no debería verse</p>`)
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

type visitas struct {
	mu     sync.Mutex
	conteo map[string]int
}

func (v *visitas) registrar(path string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.conteo[path]++
}

func (v *visitas) snapshot() map[string]int {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make(map[string]int, len(v.conteo))
	for k, n := range v.conteo {
		out[k] = n
	}
	return out
}

func configPrueba() crawler.Config {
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

func TestRastreoExtremoAExtremo(t *testing.T) {
	srv, v := sitio(t)
	nc := natstest.Conn(t)
	state := store.NewCrawlState(storetest.Pool(t))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	c, err := crawler.New(ctx, nc, state, configPrueba())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	esperadas := []string{"/", "/a", "/b", "/c"}
	deadline := time.Now().Add(20 * time.Second)
	for !todas(v.snapshot(), esperadas) {
		if time.Now().After(deadline) {
			t.Fatalf("no se visitaron todas las páginas; visitas: %v", v.snapshot())
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	cancel()

	conteo := v.snapshot()
	for path := range conteo {
		if strings.HasPrefix(path, "/privado") {
			t.Errorf("robots.txt no se respetó: se pidió %s", path)
		}
	}
	for _, path := range esperadas {
		if conteo[path] != 1 {
			t.Errorf("%s se pidió %d veces; quiero 1 (deduplicación)", path, conteo[path])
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
		t.Errorf("la revisita de /a debe programarse para dentro de una hora, es %v", rec.NextRunAt)
	}
}

func TestRastreoReintentaConBackoff(t *testing.T) {
	// Un 500 deja la URL en failed con backoff; no se reintenta de inmediato.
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

	cfg := configPrueba()
	cfg.MaxAttempts = 2
	c, err := crawler.New(ctx, nc, state, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/roto"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	// Los reintentos tienen backoff de 30 s; esta prueba solo comprueba el primer fallo.
	deadline := time.Now().Add(15 * time.Second)
	for {
		rec, err := state.Get(context.Background(), srv.URL+"/roto")
		if err == nil && rec.State == crawler.StateFailed && rec.Attempts == 1 {
			if rec.LastStatus != 500 || rec.NextRunAt.Before(time.Now().Add(20*time.Second)) {
				t.Errorf("tras el primer fallo: %+v", rec)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("la URL no pasó a failed; último estado: %+v (err %v)", rec, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestSemillasCiclo(t *testing.T) {
	nc := natstest.Conn(t)
	ctx := t.Context()
	state := store.NewCrawlState(storetest.Pool(t))
	c, err := crawler.New(ctx, nc, state, configPrueba())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.AddSeed(ctx, "ftp://no-http.org/"); err != crawler.ErrInvalidSeed {
		t.Errorf("URL inválida: err = %v, quiero ErrInvalidSeed", err)
	}
	seed, err := c.AddSeed(ctx, "https://Docs.Example.com:443/guia/")
	if err != nil {
		t.Fatal(err)
	}
	if seed.Host != "docs.example.com" || seed.URL != "https://docs.example.com/guia/" {
		t.Errorf("semilla = %+v", seed)
	}
	if _, err := c.AddSeed(ctx, "https://docs.example.com/otra"); err != crawler.ErrSeedExists {
		t.Errorf("host repetido: err = %v, quiero ErrSeedExists", err)
	}

	// Las semillas sobreviven a un nuevo rastreador conectado al mismo NATS y a la misma base.
	c2, err := crawler.New(ctx, nc, state, configPrueba())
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
		t.Errorf("quitar dos veces: err = %v, quiero ErrSeedNotFound", err)
	}
	lista, err = c.ListSeeds(ctx)
	if err != nil || len(lista) != 0 {
		t.Errorf("ListSeeds = %v, %v; quiero vacío", lista, err)
	}
}

func todas(conteo map[string]int, paths []string) bool {
	for _, p := range paths {
		if conteo[p] == 0 {
			return false
		}
	}
	return true
}
