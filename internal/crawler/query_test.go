package crawler

import (
	"net/url"
	"testing"
)

func TestExcludedByQueryDescartaSoloConQueryCuandoEstaActivo(t *testing.T) {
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
		t.Error("una URL con query debe excluirse cuando la opción está activa")
	}
	if activo.excludedByQuery(con("https://onnasoft.us/en/blog")) {
		t.Error("una URL sin query no debe excluirse")
	}
	if inactivo.excludedByQuery(con("https://onnasoft.us/en/blog?tag=apis")) {
		t.Error("sin la opción activa, nada se excluye por query")
	}
}
