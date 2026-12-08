package store_test

import (
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func TestCrawlStateSummaryCuentaEstadosYDocumentosPorHost(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	state := store.NewCrawlState(pool)
	docs := store.NewDocuments(pool)

	now := time.Now()
	for _, u := range []string{"https://uno.test/", "https://uno.test/a"} {
		if err := state.Discover(ctx, u, "uno.test", 0, "seed", now); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.Discover(ctx, "https://dos.test/", "dos.test", 0, "seed", now); err != nil {
		t.Fatal(err)
	}

	// Un documento de uno.test, guardado como lo hace el rastreador.
	doc := docPrueba("https://uno.test/doc", "contenido de prueba")
	rec, err := docs.Lookup(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.Commit(ctx, doc, rec); err != nil {
		t.Fatal(err)
	}

	resumen, err := state.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	por := map[string]crawler.HostSummary{}
	for _, h := range resumen {
		por[h.Host] = h
	}
	uno, ok := por["uno.test"]
	if !ok || uno.States["pending"] != 2 || uno.Documents != 1 || uno.LastActivity.IsZero() {
		t.Errorf("uno.test = %+v", uno)
	}
	if dos, ok := por["dos.test"]; !ok || dos.States["pending"] != 1 || dos.Documents != 0 {
		t.Errorf("dos.test = %+v", dos)
	}
}
