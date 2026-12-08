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

	vacio, err := hr.Get(ctx, "nuevo.example")
	if err != nil || vacio != (crawler.HostRender{}) {
		t.Fatalf("un host desconocido debe dar el valor cero: %+v, %v", vacio, err)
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
		t.Errorf("guardado %+v, leído %+v", want, got)
	}

	// Una observación sin decisión se guarda sin fecha.
	if err := hr.Save(ctx, "spa.example", crawler.HostRender{Samples: 1, JSVotes: 1}); err != nil {
		t.Fatal(err)
	}
	got, _ = hr.Get(ctx, "spa.example")
	if got.Mode != "" || !got.DecidedAt.IsZero() || got.Samples != 1 {
		t.Errorf("observación sin decisión: %+v", got)
	}
}
