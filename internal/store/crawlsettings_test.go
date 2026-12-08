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
		t.Fatalf("sin valor guardado debe dar cero: %v, %v", d, err)
	}
	if err := s.SetRevisitInterval(ctx, "", 72*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRevisitInterval(ctx, "", 168*time.Hour); err != nil {
		t.Fatal(err)
	}
	d, err := s.RevisitInterval(ctx, "")
	if err != nil || d != 168*time.Hour {
		t.Errorf("intervalo = %v, %v; quiero 168h (la última escritura)", d, err)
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
		t.Errorf("afectó %d URLs; quiero 1 (solo las done)", n)
	}

	var nextVencida bool
	var etag, lastMod string
	if err := pool.QueryRow(ctx,
		`SELECT next_run_at <= now(), etag, last_modified FROM crawl_urls WHERE url = $1`,
		"https://ejemplo.test/hecha").Scan(&nextVencida, &etag, &lastMod); err != nil {
		t.Fatal(err)
	}
	if !nextVencida || etag != "" || lastMod != "" {
		t.Errorf("la página terminada debe quedar vencida sin ETag: vencida=%v etag=%q lm=%q", nextVencida, etag, lastMod)
	}

	var pendienteFutura bool
	if err := pool.QueryRow(ctx,
		`SELECT next_run_at > now() FROM crawl_urls WHERE url = $1`,
		"https://ejemplo.test/pendiente").Scan(&pendienteFutura); err != nil {
		t.Fatal(err)
	}
	if !pendienteFutura {
		t.Error("una URL pendiente no debe tocarse")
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
		t.Errorf("dominio onnasoft.us = %v; quiero 6h", d)
	}
	if d, _ := s.RevisitInterval(ctx, "sin-propio.test"); d != 0 {
		t.Errorf("un dominio sin valor propio debe dar cero: %v", d)
	}
	lista, err := s.ListHostRevisits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(lista) != 2 || lista["onnasoft.us"] != 6*time.Hour || lista["example.com"] != 72*time.Hour {
		t.Errorf("lista por dominio = %v; quiero solo los dos dominios con valor propio", lista)
	}
	if _, ok := lista[""]; ok {
		t.Error("el global no debe aparecer como dominio")
	}

	// Con 0 se quita el valor propio y el dominio vuelve al global.
	if err := s.SetRevisitInterval(ctx, "onnasoft.us", 0); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.RevisitInterval(ctx, "onnasoft.us"); d != 0 {
		t.Errorf("tras borrar, el dominio debe quedar sin valor propio: %v", d)
	}
	if d, _ := s.RevisitInterval(ctx, ""); d != 24*time.Hour {
		t.Errorf("borrar un dominio no debe tocar el global: %v", d)
	}
}
