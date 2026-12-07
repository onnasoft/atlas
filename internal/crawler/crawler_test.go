package crawler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

// startNATS levanta un servidor NATS con JetStream en un puerto libre y devuelve un cliente conectado.
func startNATS(t *testing.T) *nats.Conn {
	t.Helper()
	s, err := natsserver.NewServer(&natsserver.Options{
		JetStream: true,
		StoreDir:  t.TempDir(),
		Port:      -1,
		NoLog:     true,
		NoSigs:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(5 * time.Second) {
		t.Fatal("el servidor NATS no arrancó")
	}
	t.Cleanup(s.Shutdown)

	nc, err := nats.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return nc
}

func TestFrontierDeduplicaYEntrega(t *testing.T) {
	nc := startNATS(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	f, err := NewFrontier(ctx, nc)
	if err != nil {
		t.Fatal(err)
	}
	task := Task{URL: "https://example.org/", Depth: 0, Source: "seed"}
	if ok, err := f.Enqueue(ctx, task); err != nil || !ok {
		t.Fatalf("primer Enqueue = %v, %v; quiero true, nil", ok, err)
	}
	if ok, _ := f.Enqueue(ctx, task); ok {
		t.Fatal("el segundo Enqueue de la misma URL debía devolver false")
	}

	entregas := make(chan Task, 4)
	go func() {
		_ = f.Consume(ctx, 1, func(_ context.Context, t Task) error {
			entregas <- t
			return nil
		})
	}()
	select {
	case got := <-entregas:
		if got != task {
			t.Errorf("entregado %+v, quiero %+v", got, task)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("la tarea no llegó al consumidor")
	}
}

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

func TestCrawlerExtremoAExtremo(t *testing.T) {
	srv, v := sitio(t)
	nc := startNATS(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	c, err := New(ctx, nc, Config{
		UserAgent:       "AtlasTest/1.0",
		MaxDepth:        5,
		MaxPagesPerHost: 100,
		DelayPerHost:    0,
		Workers:         2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	// Esperamos a que aparezcan todas las páginas permitidas y luego un rato de silencio.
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
}

func todas(conteo map[string]int, paths []string) bool {
	for _, p := range paths {
		if conteo[p] == 0 {
			return false
		}
	}
	return true
}

func TestSemillasCiclo(t *testing.T) {
	nc := startNATS(t)
	ctx := t.Context()
	c, err := New(ctx, nc, Config{UserAgent: "AtlasTest/1.0", MaxDepth: 2, MaxPagesPerHost: 10, Workers: 1})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.AddSeed(ctx, "ftp://no-http.org/"); err != ErrInvalidSeed {
		t.Errorf("URL inválida: err = %v, quiero ErrInvalidSeed", err)
	}
	seed, err := c.AddSeed(ctx, "https://Docs.Example.com:443/guia/")
	if err != nil {
		t.Fatal(err)
	}
	if seed.Host != "docs.example.com" || seed.URL != "https://docs.example.com/guia/" {
		t.Errorf("semilla = %+v", seed)
	}
	if _, err := c.AddSeed(ctx, "https://docs.example.com/otra"); err != ErrSeedExists {
		t.Errorf("host repetido: err = %v, quiero ErrSeedExists", err)
	}
	if !c.inScope("docs.example.com") {
		t.Error("el host de la semilla debe estar en alcance")
	}

	// Las semillas sobreviven a un nuevo rastreador conectado al mismo NATS.
	c2, err := New(ctx, nc, Config{UserAgent: "AtlasTest/1.0", MaxDepth: 2, Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !c2.inScope("docs.example.com") {
		t.Error("tras reiniciar, la semilla debe seguir en alcance")
	}

	if err := c.RemoveSeed(ctx, "docs.example.com"); err != nil {
		t.Fatal(err)
	}
	if c.inScope("docs.example.com") {
		t.Error("tras quitarla, el host ya no debe estar en alcance")
	}
	if err := c.RemoveSeed(ctx, "docs.example.com"); err != ErrSeedNotFound {
		t.Errorf("quitar dos veces: err = %v, quiero ErrSeedNotFound", err)
	}
	lista, err := c.ListSeeds(ctx)
	if err != nil || len(lista) != 0 {
		t.Errorf("ListSeeds = %v, %v; quiero vacío", lista, err)
	}
}
