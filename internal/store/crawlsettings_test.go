package store_test

import (
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func TestCrawlSettingsGuardaElIntervaloDeRevisita(t *testing.T) {
	ctx := t.Context()
	s := store.NewCrawlSettings(storetest.Pool(t))

	if d, err := s.RevisitInterval(ctx, ""); err != nil || d != 0 {
		t.Fatalf("without a stored value it must return zero: %v, %v", d, err)
	}
	if err := s.SetRevisitInterval(ctx, "", 72*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRevisitInterval(ctx, "", 168*time.Hour); err != nil {
		t.Fatal(err)
	}
	d, err := s.RevisitInterval(ctx, "")
	if err != nil || d != 168*time.Hour {
		t.Errorf("interval = %v, %v; want 168h (the last write)", d, err)
	}
}

func TestForceRevisitSoloTocaLasPaginasTerminadas(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	state := store.NewCrawlState(pool)
	futuro := time.Now().Add(24 * time.Hour)

	insertar := func(url, st string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `
			INSERT INTO crawl_urls (url, host, depth, source, state, next_run_at, etag, last_modified)
			VALUES ($1, 'ejemplo.test', 0, 'seed', $2, $3, '"v1"', 'ayer')`, url, st, futuro); err != nil {
			t.Fatal(err)
		}
	}
	insertar("https://ejemplo.test/hecha", "done")
	insertar("https://ejemplo.test/pendiente", "pending")

	n, err := state.ForceRevisit(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("affected %d URLs; want 1 (only the done ones)", n)
	}

	var nextDue bool
	var etag, lastMod string
	if err := pool.QueryRow(ctx,
		`SELECT next_run_at <= now(), etag, last_modified FROM crawl_urls WHERE url = $1`,
		"https://ejemplo.test/hecha").Scan(&nextDue, &etag, &lastMod); err != nil {
		t.Fatal(err)
	}
	if !nextDue || etag != "" || lastMod != "" {
		t.Errorf("the finished page must be due without ETag: due=%v etag=%q lm=%q", nextDue, etag, lastMod)
	}

	var pendienteFutura bool
	if err := pool.QueryRow(ctx,
		`SELECT next_run_at > now() FROM crawl_urls WHERE url = $1`,
		"https://ejemplo.test/pendiente").Scan(&pendienteFutura); err != nil {
		t.Fatal(err)
	}
	if !pendienteFutura {
		t.Error("a pending URL must not be touched")
	}
}

func TestCrawlSettingsIntervaloPorDominio(t *testing.T) {
	ctx := t.Context()
	s := store.NewCrawlSettings(storetest.Pool(t))

	if err := s.SetRevisitInterval(ctx, "", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRevisitInterval(ctx, "onnasoft.us", 6*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRevisitInterval(ctx, "example.com", 72*time.Hour); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.RevisitInterval(ctx, "onnasoft.us"); d != 6*time.Hour {
		t.Errorf("domain onnasoft.us = %v; want 6h", d)
	}
	if d, _ := s.RevisitInterval(ctx, "no-own.test"); d != 0 {
		t.Errorf("a domain without its own value must return zero: %v", d)
	}
	list, err := s.ListHostRevisits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list["onnasoft.us"] != 6*time.Hour || list["example.com"] != 72*time.Hour {
		t.Errorf("per-domain list = %v; want only the two domains with their own value", list)
	}
	if _, ok := list[""]; ok {
		t.Error("the global one must not appear as a domain")
	}

	// With 0 the own value is removed and the domain goes back to the global one.
	if err := s.SetRevisitInterval(ctx, "onnasoft.us", 0); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.RevisitInterval(ctx, "onnasoft.us"); d != 0 {
		t.Errorf("after deleting, the domain must have no own value: %v", d)
	}
	if d, _ := s.RevisitInterval(ctx, ""); d != 24*time.Hour {
		t.Errorf("deleting a domain must not touch the global one: %v", d)
	}
}
