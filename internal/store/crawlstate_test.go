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
	// Discovering again does not duplicate or change the state.
	if err := s.Discover(ctx, u, "docs.example.com", 1, "link", now); err != nil {
		t.Fatal(err)
	}

	claimed, err := s.ClaimDue(ctx, now, time.Minute, 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimDue = %v, %v; want one URL", claimed, err)
	}
	if claimed[0].State != crawler.StateInFlight || claimed[0].Attempts != 1 {
		t.Errorf("tras despachar: %+v", claimed[0])
	}
	// It is already in_flight: it is not dispatched again.
	if again, _ := s.ClaimDue(ctx, now, time.Minute, 10); len(again) != 0 {
		t.Errorf("an in_flight URL was dispatched again: %v", again)
	}

	// An attempt with another number cannot complete the URL.
	if err := s.Complete(ctx, u, "despacho-ajeno", crawler.Outcome{State: crawler.StateDone}); !errors.Is(err, crawler.ErrStaleAttempt) {
		t.Errorf("foreign attempt: err = %v, want ErrStaleAttempt", err)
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
		t.Errorf("NextRunAt = %v, want the revisit %v", rec.NextRunAt, revisit)
	}
	// Before the revisit it is not dispatched again.
	if early, _ := s.ClaimDue(ctx, now, time.Minute, 10); len(early) != 0 {
		t.Errorf("dispatched before the revisit: %v", early)
	}
	// At the revisit it is, with a new dispatch (different identifier).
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
		t.Fatal("not dispatched")
	}
	// The worker died: once the lease has passed, the URL returns to pending.
	n, err := s.RecoverExpired(ctx, now.Add(2*time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("RecoverExpired = %d, %v; want 1", n, err)
	}
	rec, _ := s.Get(ctx, u)
	if rec.State != crawler.StatePending {
		t.Errorf("estado tras recuperar: %s", rec.State)
	}
	// The attempt of the dead worker can no longer complete.
	if err := s.Complete(ctx, u, first[0].DispatchID, crawler.Outcome{State: crawler.StateDone}); !errors.Is(err, crawler.ErrStaleAttempt) {
		t.Errorf("completar un despacho recuperado: err = %v", err)
	}
	if claimed, _ := s.ClaimDue(ctx, now.Add(2*time.Minute), time.Minute, 10); len(claimed) != 1 || claimed[0].Attempts != 2 {
		t.Errorf("reintento tras recuperar: %+v", claimed)
	}
}

func TestCrawlStateSkipHostYReactiemptynDeSemilla(t *testing.T) {
	ctx := t.Context()
	s := store.NewCrawlState(storetest.Pool(t))
	now := time.Now()
	const u = "https://other.example.org/"
	_ = s.Discover(ctx, u, "other.example.org", 0, "seed", now)

	if err := s.SkipHost(ctx, "other.example.org"); err != nil {
		t.Fatal(err)
	}
	if rec, _ := s.Get(ctx, u); rec.State != crawler.StateSkipped {
		t.Fatalf("tras SkipHost: %s", rec.State)
	}
	// A link does not reactivate a dropped URL; adding the seed again does.
	_ = s.Discover(ctx, u, "other.example.org", 1, "link", now)
	if rec, _ := s.Get(ctx, u); rec.State != crawler.StateSkipped {
		t.Errorf("a link reactivated a dropped URL: %s", rec.State)
	}
	_ = s.Discover(ctx, u, "other.example.org", 0, "seed", now)
	if rec, _ := s.Get(ctx, u); rec.State != crawler.StatePending {
		t.Errorf("the seed should have reactivated it: %s", rec.State)
	}
}

func TestCrawlStateGetInexistente(t *testing.T) {
	s := store.NewCrawlState(storetest.Pool(t))
	if _, err := s.Get(t.Context(), "https://nunca.example/"); !errors.Is(err, crawler.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
