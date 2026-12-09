package store_test

import (
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func TestReportSavedAndLoaded(t *testing.T) {
	ctx := t.Context()
	reports := store.NewReports(storetest.Pool(t))

	if _, _, found, err := reports.Load(ctx); err != nil || found {
		t.Fatalf("no report is saved yet: found %v, err %v", found, err)
	}
	if err := reports.Save(ctx, []byte(`{"Summary":{}}`)); err != nil {
		t.Fatal(err)
	}
	if err := reports.Save(ctx, []byte(`{"Queries":[]}`)); err != nil {
		t.Fatal(err)
	}
	payload, at, found, err := reports.Load(ctx)
	// JSONB normalizes the spacing, so check the content of the last save, not its exact bytes.
	if err != nil || !found || !strings.Contains(string(payload), "Queries") || strings.Contains(string(payload), "Summary") || at.IsZero() {
		t.Errorf("payload %s, at %v, found %v, err %v; the last save must replace the previous one", payload, at, found, err)
	}
}
