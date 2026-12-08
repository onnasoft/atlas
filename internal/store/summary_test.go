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
	for _, u := range []string{"https://one.test/", "https://one.test/a"} {
		if err := state.Discover(ctx, u, "one.test", 0, "seed", now); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.Discover(ctx, "https://two.test/", "two.test", 0, "seed", now); err != nil {
		t.Fatal(err)
	}

	// A document of one.test, stored the way the crawler does it.
	doc := testDoc("https://one.test/doc", "test content")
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
	byHost := map[string]crawler.HostSummary{}
	for _, h := range resumen {
		byHost[h.Host] = h
	}
	one, ok := byHost["one.test"]
	if !ok || one.States["pending"] != 2 || one.Documents != 1 || one.LastActivity.IsZero() {
		t.Errorf("one.test = %+v", one)
	}
	if two, ok := byHost["two.test"]; !ok || two.States["pending"] != 1 || two.Documents != 0 {
		t.Errorf("two.test = %+v", two)
	}
}
