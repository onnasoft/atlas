package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func TestCrawlStateCicloDeIntento(t *testing.T) {
	ctx := t.Context()
	s := store.NewCrawlState(storetest.Pool(t))
	now := time.Now()
	const u = "https://docs.example.com/a"

	if err := s.Discover(ctx, u, "docs.example.com", 1, "link", now); err != nil {
		t.Fatal(err)
	}
	// Descubrir de nuevo no duplica ni cambia el estado.
	if err := s.Discover(ctx, u, "docs.example.com", 1, "link", now); err != nil {
		t.Fatal(err)
	}

	claimed, err := s.ClaimDue(ctx, now, time.Minute, 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimDue = %v, %v; quiero una URL", claimed, err)
	}
	if claimed[0].State != crawler.StateInFlight || claimed[0].Attempts != 1 {
		t.Errorf("tras despachar: %+v", claimed[0])
	}
	// Ya está in_flight: no se vuelve a despachar.
	if again, _ := s.ClaimDue(ctx, now, time.Minute, 10); len(again) != 0 {
		t.Errorf("una URL in_flight se despachó otra vez: %v", again)
	}

	// Un intento de otro número no puede completar la URL.
	if err := s.Complete(ctx, u, "despacho-ajeno", crawler.Outcome{State: crawler.StateDone}); !errors.Is(err, crawler.ErrStaleAttempt) {
		t.Errorf("intento ajeno: err = %v, quiero ErrStaleAttempt", err)
	}

	revisit := now.Add(time.Hour)
	fetched := now
	err = s.Complete(ctx, u, claimed[0].DispatchID, crawler.Outcome{State: crawler.StateDone, NextRunAt: revisit, HTTPStatus: 200,
		ETag: `"v1"`, LastModified: "Mon, 01 Jan 2024 00:00:00 GMT", FetchedAt: fetched})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := s.Get(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State != crawler.StateDone || rec.ETag != `"v1"` || rec.Attempts != 0 || rec.LastStatus != 200 {
		t.Errorf("tras completar: %+v", rec)
	}
	if rec.NextRunAt.Before(revisit.Add(-time.Second)) {
		t.Errorf("NextRunAt = %v, quiero la revisita %v", rec.NextRunAt, revisit)
	}
	// Antes de la revisita no vuelve a despacharse.
	if early, _ := s.ClaimDue(ctx, now, time.Minute, 10); len(early) != 0 {
		t.Errorf("se despachó antes de la revisita: %v", early)
	}
	// En la revisita sí, con un despacho nuevo (distinto identificador).
	later, err := s.ClaimDue(ctx, revisit.Add(time.Second), time.Minute, 10)
	if err != nil || len(later) != 1 || later[0].DispatchID == claimed[0].DispatchID {
		t.Errorf("revisita = %+v, %v", later, err)
	}
}

func TestCrawlStateRecuperaLeasesVencidos(t *testing.T) {
	ctx := t.Context()
	s := store.NewCrawlState(storetest.Pool(t))
	now := time.Now()
	const u = "https://docs.example.com/b"
	_ = s.Discover(ctx, u, "docs.example.com", 0, "seed", now)

	first, _ := s.ClaimDue(ctx, now, time.Minute, 10)
	if len(first) != 1 {
		t.Fatal("no se despachó")
	}
	// El worker murió: pasado el lease, la URL vuelve a pending.
	n, err := s.RecoverExpired(ctx, now.Add(2*time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("RecoverExpired = %d, %v; quiero 1", n, err)
	}
	rec, _ := s.Get(ctx, u)
	if rec.State != crawler.StatePending {
		t.Errorf("estado tras recuperar: %s", rec.State)
	}
	// El intento del worker muerto ya no puede completarse.
	if err := s.Complete(ctx, u, first[0].DispatchID, crawler.Outcome{State: crawler.StateDone}); !errors.Is(err, crawler.ErrStaleAttempt) {
		t.Errorf("completar un despacho recuperado: err = %v", err)
	}
	if claimed, _ := s.ClaimDue(ctx, now.Add(2*time.Minute), time.Minute, 10); len(claimed) != 1 || claimed[0].Attempts != 2 {
		t.Errorf("reintento tras recuperar: %+v", claimed)
	}
}

func TestCrawlStateSkipHostYReactivacionDeSemilla(t *testing.T) {
	ctx := t.Context()
	s := store.NewCrawlState(storetest.Pool(t))
	now := time.Now()
	const u = "https://otro.example.org/"
	_ = s.Discover(ctx, u, "otro.example.org", 0, "seed", now)

	if err := s.SkipHost(ctx, "otro.example.org"); err != nil {
		t.Fatal(err)
	}
	if rec, _ := s.Get(ctx, u); rec.State != crawler.StateSkipped {
		t.Fatalf("tras SkipHost: %s", rec.State)
	}
	// Un enlace no reactiva una URL descartada; volver a añadir la semilla sí.
	_ = s.Discover(ctx, u, "otro.example.org", 1, "link", now)
	if rec, _ := s.Get(ctx, u); rec.State != crawler.StateSkipped {
		t.Errorf("un enlace reactivó una URL descartada: %s", rec.State)
	}
	_ = s.Discover(ctx, u, "otro.example.org", 0, "seed", now)
	if rec, _ := s.Get(ctx, u); rec.State != crawler.StatePending {
		t.Errorf("la semilla debía reactivarla: %s", rec.State)
	}
}

func TestCrawlStateGetInexistente(t *testing.T) {
	s := store.NewCrawlState(storetest.Pool(t))
	if _, err := s.Get(t.Context(), "https://nunca.example/"); !errors.Is(err, crawler.ErrNotFound) {
		t.Errorf("err = %v, quiero ErrNotFound", err)
	}
}
