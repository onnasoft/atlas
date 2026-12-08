// Package contract holds the conformance tests for the persistence contracts. Every implementation of
// crawler.CrawlState or document.Index must pass them: they verify the invariants documented on those
// interfaces.
package contract

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/crawler"
)

// CrawlState runs the conformance tests for crawler.CrawlState. newState must return an empty
// implementation on every call.
func CrawlState(t *testing.T, newState func(t testing.TB) crawler.CrawlState) {
	t.Run("Discover registers pending and is idempotent", func(t *testing.T) {
		s := newState(t)
		ctx := t.Context()
		now := time.Now()
		url := "https://contract.test/a"
		if err := s.Discover(ctx, url, "contract.test", 2, "link", now); err != nil {
			t.Fatal(err)
		}
		r, err := s.Get(ctx, url)
		if err != nil || r.State != crawler.StatePending || r.Depth != 2 || r.Source != "link" {
			t.Fatalf("new record = %+v, %v", r, err)
		}
		if err := s.Discover(ctx, url, "contract.test", 5, "seed", now); err != nil {
			t.Fatal(err)
		}
		r, _ = s.Get(ctx, url)
		if r.Depth != 2 || r.Source != "link" {
			t.Errorf("a known URL must not change: depth=%d source=%q", r.Depth, r.Source)
		}
	})

	t.Run("a seed reactivates a skipped URL and a link does not", func(t *testing.T) {
		s := newState(t)
		ctx := t.Context()
		now := time.Now()
		link := "https://contract.test/link"
		seed := "https://contract.test/seed"
		for _, u := range []string{link, seed} {
			if err := s.Discover(ctx, u, "contract.test", 0, "link", now); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.SkipHost(ctx, "contract.test"); err != nil {
			t.Fatal(err)
		}
		if err := s.Discover(ctx, link, "contract.test", 0, "link", now); err != nil {
			t.Fatal(err)
		}
		if err := s.Discover(ctx, seed, "contract.test", 0, "seed", now); err != nil {
			t.Fatal(err)
		}
		if r, _ := s.Get(ctx, link); r.State != crawler.StateSkipped {
			t.Errorf("a link must not reactivate a skipped URL: %s", r.State)
		}
		if r, _ := s.Get(ctx, seed); r.State != crawler.StatePending {
			t.Errorf("a seed must reactivate a skipped URL: %s", r.State)
		}
	})

	t.Run("ClaimDue takes only due URLs and moves them to in_flight", func(t *testing.T) {
		s := newState(t)
		ctx := t.Context()
		now := time.Now()
		due := "https://contract.test/due"
		future := "https://contract.test/future"
		if err := s.Discover(ctx, due, "contract.test", 0, "seed", now); err != nil {
			t.Fatal(err)
		}
		if err := s.Discover(ctx, future, "contract.test", 0, "link", now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		claimed, err := s.ClaimDue(ctx, now, time.Minute, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(claimed) != 1 || claimed[0].URL != due {
			t.Fatalf("claimed %+v; only the due URL should be claimed", claimed)
		}
		r, _ := s.Get(ctx, due)
		if r.State != crawler.StateInFlight || r.DispatchID == "" || r.Attempts != 1 {
			t.Errorf("after claiming: %+v", r)
		}
		if again, _ := s.ClaimDue(ctx, now, time.Minute, 10); len(again) != 0 {
			t.Errorf("an in_flight URL cannot be claimed again: %+v", again)
		}
	})

	t.Run("two concurrent claims never take the same URL", func(t *testing.T) {
		s := newState(t)
		ctx := t.Context()
		now := time.Now()
		for i := 0; i < 20; i++ {
			u := "https://contract.test/c" + string(rune('a'+i))
			if err := s.Discover(ctx, u, "contract.test", 0, "seed", now); err != nil {
				t.Fatal(err)
			}
		}
		var mu sync.Mutex
		seen := map[string]int{}
		var wg sync.WaitGroup
		for w := 0; w < 4; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				recs, err := s.ClaimDue(ctx, now, time.Minute, 20)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				for _, r := range recs {
					seen[r.URL]++
				}
			}()
		}
		wg.Wait()
		for u, n := range seen {
			if n != 1 {
				t.Errorf("%s was claimed %d times", u, n)
			}
		}
		if len(seen) != 20 {
			t.Errorf("claimed %d URLs; want 20", len(seen))
		}
	})

	t.Run("Complete with a stale dispatch changes nothing", func(t *testing.T) {
		s := newState(t)
		ctx := t.Context()
		now := time.Now()
		u := "https://contract.test/stale"
		if err := s.Discover(ctx, u, "contract.test", 0, "seed", now); err != nil {
			t.Fatal(err)
		}
		recs, err := s.ClaimDue(ctx, now, time.Minute, 1)
		if err != nil || len(recs) != 1 {
			t.Fatalf("claim: %+v, %v", recs, err)
		}
		err = s.Complete(ctx, u, "dispatch-that-does-not-exist", crawler.Outcome{State: crawler.StateDone})
		if !errors.Is(err, crawler.ErrStaleAttempt) {
			t.Errorf("error = %v; want ErrStaleAttempt", err)
		}
		if r, _ := s.Get(ctx, u); r.State != crawler.StateInFlight {
			t.Errorf("a stale dispatch must not change the state: %s", r.State)
		}
	})

	t.Run("Complete with the current dispatch stores the result and done resets Attempts", func(t *testing.T) {
		s := newState(t)
		ctx := t.Context()
		now := time.Now()
		u := "https://contract.test/current"
		if err := s.Discover(ctx, u, "contract.test", 0, "seed", now); err != nil {
			t.Fatal(err)
		}
		recs, _ := s.ClaimDue(ctx, now, time.Minute, 1)
		if len(recs) != 1 {
			t.Fatal("empty claim")
		}
		out := crawler.Outcome{State: crawler.StateDone, NextRunAt: now.Add(time.Hour), HTTPStatus: 200, ETag: `"v1"`, FetchedAt: now}
		if err := s.Complete(ctx, u, recs[0].DispatchID, out); err != nil {
			t.Fatal(err)
		}
		r, _ := s.Get(ctx, u)
		if r.State != crawler.StateDone || r.Attempts != 0 || r.ETag != `"v1"` || r.LastStatus != 200 {
			t.Errorf("after completing: %+v", r)
		}
	})

	t.Run("RecoverExpired returns to pending only the expired leases", func(t *testing.T) {
		s := newState(t)
		ctx := t.Context()
		now := time.Now()
		u := "https://contract.test/lease"
		if err := s.Discover(ctx, u, "contract.test", 0, "seed", now); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ClaimDue(ctx, now, time.Minute, 1); err != nil {
			t.Fatal(err)
		}
		if n, _ := s.RecoverExpired(ctx, now.Add(30*time.Second)); n != 0 {
			t.Errorf("a lease still valid must not be recovered: %d", n)
		}
		if n, _ := s.RecoverExpired(ctx, now.Add(2*time.Minute)); n != 1 {
			t.Errorf("an expired lease must be recovered: %d", n)
		}
		if r, _ := s.Get(ctx, u); r.State != crawler.StatePending {
			t.Errorf("after recovering: %s", r.State)
		}
	})

	t.Run("SkipHost does not touch in_flight", func(t *testing.T) {
		s := newState(t)
		ctx := t.Context()
		now := time.Now()
		inFlight := "https://contract.test/inflight"
		pending := "https://contract.test/pending"
		if err := s.Discover(ctx, inFlight, "contract.test", 0, "seed", now); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ClaimDue(ctx, now, time.Minute, 1); err != nil {
			t.Fatal(err)
		}
		if err := s.Discover(ctx, pending, "contract.test", 0, "link", now); err != nil {
			t.Fatal(err)
		}
		if err := s.SkipHost(ctx, "contract.test"); err != nil {
			t.Fatal(err)
		}
		if r, _ := s.Get(ctx, pending); r.State != crawler.StateSkipped {
			t.Errorf("pending must move to skipped: %s", r.State)
		}
		if r, _ := s.Get(ctx, inFlight); r.State != crawler.StateInFlight {
			t.Errorf("in_flight must not be touched: %s", r.State)
		}
	})

	t.Run("ForceRevisit affects only done URLs", func(t *testing.T) {
		s := newState(t)
		ctx := t.Context()
		now := time.Now()
		done := "https://contract.test/done"
		pending := "https://contract.test/pending2"
		if err := s.Discover(ctx, done, "contract.test", 0, "seed", now); err != nil {
			t.Fatal(err)
		}
		recs, _ := s.ClaimDue(ctx, now, time.Minute, 1)
		later := now.Add(24 * time.Hour)
		if err := s.Complete(ctx, done, recs[0].DispatchID, crawler.Outcome{State: crawler.StateDone, NextRunAt: later, ETag: `"e"`, LastModified: "yesterday", FetchedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.Discover(ctx, pending, "contract.test", 0, "link", later); err != nil {
			t.Fatal(err)
		}
		n, err := s.ForceRevisit(ctx, now)
		if err != nil || n != 1 {
			t.Fatalf("ForceRevisit affected %d (%v); want 1", n, err)
		}
		r, _ := s.Get(ctx, done)
		if r.NextRunAt.After(now.Add(time.Second)) {
			t.Errorf("the done URL must be scheduled for now: %v", r.NextRunAt)
		}
		if r.ETag != "" || r.LastModified != "" {
			t.Errorf("ETag and LastModified must be cleared: %q %q", r.ETag, r.LastModified)
		}
		if p, _ := s.Get(ctx, pending); p.State != crawler.StatePending {
			t.Errorf("a pending URL must not be touched: %s", p.State)
		}
	})

	t.Run("Get returns ErrNotFound for an unknown URL", func(t *testing.T) {
		s := newState(t)
		if _, err := s.Get(t.Context(), "https://contract.test/does-not-exist"); !errors.Is(err, crawler.ErrNotFound) {
			t.Errorf("error = %v; want ErrNotFound", err)
		}
	})
}
