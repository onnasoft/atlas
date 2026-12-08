package crawler

import (
	"net/url"
	"testing"
)

func TestExcludedByQueryDropsOnlyQueryURLsWhenEnabled(t *testing.T) {
	con := func(raw string) *url.URL {
		u, err := Normalize(raw)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	activo := &Crawler{cfg: Config{SkipQueryURLs: true}}
	inactivo := &Crawler{cfg: Config{SkipQueryURLs: false}}

	if !activo.excludedByQuery(con("https://onnasoft.us/en/blog?category=ai&tag=apis")) {
		t.Error("a URL with a query must be excluded when the option is enabled")
	}
	if activo.excludedByQuery(con("https://onnasoft.us/en/blog")) {
		t.Error("a URL without a query must not be excluded")
	}
	if inactivo.excludedByQuery(con("https://onnasoft.us/en/blog?tag=apis")) {
		t.Error("without the option enabled, nothing is excluded by query")
	}
}
