package handlers

import (
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/api/web"
)

func TestPaginaRastreadoresMuestraLaRevisitaYReindexar(t *testing.T) {
	data := crawlersPage{
		pageData: pageData{Title: "Crawlers", CSRFToken: "tok", Username: "admin", Initial: "A", Active: "crawlers"},
		Enabled:  true,
		Revisits: []revisitOption{
			{Value: "24h", Label: "Every day", Selected: true},
			{Value: "168h", Label: "Every week"},
		},
	}
	body, err := web.Render("crawlers", data)
	if err != nil {
		t.Fatal(err)
	}
	html := string(body)
	for _, quiero := range []string{
		`hx-post="/admin/crawlers/revisit"`,
		`hx-post="/admin/crawlers/reindex"`, "Reindex now",
		`<option value="24h" selected>Every day</option>`, `<option value="168h">Every week</option>`,
	} {
		if !strings.Contains(html, quiero) {
			t.Errorf("falta en la página: %s", quiero)
		}
	}
}
