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

// settingsMemory is an in-memory crawler.Settings: host "" is the global one and the rest are per domain.
type settingsMemory struct {
	mu        sync.Mutex
	intervalo map[string]time.Duration
}

func (a *settingsMemory) RevisitInterval(_ context.Context, host string) (time.Duration, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.intervalo[host], nil
}

func (a *settingsMemory) SetRevisitInterval(_ context.Context, host string, d time.Duration) error {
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

func (a *settingsMemory) ListHostRevisits(context.Context) (map[string]time.Duration, error) {
	return map[string]time.Duration{}, nil
}

// The stored interval takes precedence over the one in atlas.yaml: with 1h in the config and 150ms stored, the
// page is visited again within seconds.
func TestRevisitUsesStoredInterval(t *testing.T) {
	var visits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			return
		}
		visits.Add(1)
		page(w, `<main><p>Test content for the revisit.</p></main>`)
	}))
	t.Cleanup(srv.Close)

	nc := natstest.Conn(t)
	pool := storetest.Pool(t)
	ajustes := &settingsMemory{intervalo: map[string]time.Duration{"": 150 * time.Millisecond}}
	cfg := oneWorker()
	cfg.RevisitInterval = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, err := crawler.New(ctx, nc, store.NewCrawlState(pool), cfg,
		crawler.WithDocuments(store.NewDocuments(pool), newSink()),
		crawler.WithSettings(ajustes))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/p"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	deadline := time.Now().Add(20 * time.Second)
	for visits.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("with 150ms stored, the page should have been revisited; visits: %d", visits.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A domain's own interval takes precedence over the global one: with a global 1h and 150ms for the domain, the
// page is visited within seconds even though the global one is huge.
func TestRevisitPerDomainWins(t *testing.T) {
	var visits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			return
		}
		visits.Add(1)
		page(w, `<main><p>Test content for the per-domain revisit.</p></main>`)
	}))
	t.Cleanup(srv.Close)

	nc := natstest.Conn(t)
	pool := storetest.Pool(t)
	host := strings.TrimPrefix(srv.URL, "http://") // host:port, the key the crawler looks up with
	ajustes := &settingsMemory{intervalo: map[string]time.Duration{
		"":   time.Hour,
		host: 150 * time.Millisecond,
	}}
	cfg := oneWorker()
	cfg.RevisitInterval = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, err := crawler.New(ctx, nc, store.NewCrawlState(pool), cfg,
		crawler.WithDocuments(store.NewDocuments(pool), newSink()),
		crawler.WithSettings(ajustes))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddSeed(ctx, srv.URL+"/p"); err != nil {
		t.Fatal(err)
	}
	go func() { _ = c.Run(ctx) }()

	deadline := time.Now().Add(20 * time.Second)
	for visits.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("the domain with its own 150ms should have been revisited; visits: %d", visits.Load())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
