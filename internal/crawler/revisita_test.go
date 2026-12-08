package crawler_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/natstest"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

// ajustesMemoria es un crawler.Settings en memoria: host "" es el global y el resto son por dominio.
type ajustesMemoria struct {
	mu        sync.Mutex
	intervalo map[string]time.Duration
}

func (a *ajustesMemoria) RevisitInterval(_ context.Context, host string) (time.Duration, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.intervalo[host], nil
}

func (a *ajustesMemoria) SetRevisitInterval(_ context.Context, host string, d time.Duration) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.intervalo == nil {
		a.intervalo = map[string]time.Duration{}
	}
	if d == 0 {
		delete(a.intervalo, host)
	} else {
		a.intervalo[host] = d
	}
	return nil
}

func (a *ajustesMemoria) ListHostRevisits(context.Context) (map[string]time.Duration, error) {
	return map[string]time.Duration{}, nil
}

// El intervalo guardado manda sobre el de atlas.yaml: con 1h en la configuración y 150ms guardados, la
// página se vuelve a visitar en segundos.
func TestRevisitaUsaElIntervaloGuardado(t *testing.T) {
	var visitas atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			return
		}
		visitas.Add(1)
		page(w, `<main><p>Contenido de prueba para la revisita.</p></main>`)
	}))
	t.Cleanup(srv.Close)

	nc := natstest.Conn(t)
	pool := storetest.Pool(t)
	ajustes := &ajustesMemoria{intervalo: map[string]time.Duration{"": 150 * time.Millisecond}}
	cfg := unUnHilo()
	cfg.RevisitInterval = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, err := crawler.New(ctx, nc, store.NewCrawlState(pool), cfg,
		crawler.WithDocuments(store.NewDocuments(pool), newSumidero()),
		crawler.WithSettings(ajustes))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/p"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	deadline := time.Now().Add(20 * time.Second)
	for visitas.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("con 150ms guardados, la página debía revisitarse; visitas: %d", visitas.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// El intervalo propio de un dominio manda sobre el global: con 1h global y 150ms para el dominio, la
// página se visita en segundos aunque el global sea enorme.
func TestRevisitaPorDominioManda(t *testing.T) {
	var visitas atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			return
		}
		visitas.Add(1)
		page(w, `<main><p>Contenido de prueba para la revisita por dominio.</p></main>`)
	}))
	t.Cleanup(srv.Close)

	nc := natstest.Conn(t)
	pool := storetest.Pool(t)
	host := strings.TrimPrefix(srv.URL, "http://") // host:puerto, la clave con la que el crawler busca
	ajustes := &ajustesMemoria{intervalo: map[string]time.Duration{
		"":   time.Hour,
		host: 150 * time.Millisecond,
	}}
	cfg := unUnHilo()
	cfg.RevisitInterval = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, err := crawler.New(ctx, nc, store.NewCrawlState(pool), cfg,
		crawler.WithDocuments(store.NewDocuments(pool), newSumidero()),
		crawler.WithSettings(ajustes))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/p"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	deadline := time.Now().Add(20 * time.Second)
	for visitas.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("el dominio con 150ms propios debía revisitarse; visitas: %d", visitas.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
