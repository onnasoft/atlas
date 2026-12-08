package store_test

import (
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func TestHostRendersGuardaYRecuerdaLaDecision(t *testing.T) {
	ctx := t.Context()
	hr := store.NewHostRenders(storetest.Pool(t))

	empty, err := hr.Get(ctx, "new.example")
	if err != nil || empty != (crawler.HostRender{}) {
		t.Fatalf("an unknown host must return the zero value: %+v, %v", empty, err)
	}

	decidido := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	want := crawler.HostRender{Mode: "js", Samples: 3, JSVotes: 2, DecidedAt: decidido}
	if err := hr.Save(ctx, "spa.example", want); err != nil {
		t.Fatal(err)
	}
	got, err := hr.Get(ctx, "spa.example")
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != want.Mode || got.Samples != want.Samples || got.JSVotes != want.JSVotes || !got.DecidedAt.Equal(decidido) {
		t.Errorf("saved %+v, read %+v", want, got)
	}

	// An observation without a decision is stored without a date.
	if err := hr.Save(ctx, "spa.example", crawler.HostRender{Samples: 1, JSVotes: 1}); err != nil {
		t.Fatal(err)
	}
	got, _ = hr.Get(ctx, "spa.example")
	if got.Mode != "" || !got.DecidedAt.IsZero() || got.Samples != 1 {
		t.Errorf("observation without a decision: %+v", got)
	}
}
