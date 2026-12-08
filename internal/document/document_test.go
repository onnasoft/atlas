package document

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// The non-ASCII words in these fixtures (línea, café, ñandú, español) are deliberate: they exercise
// UTF-8 handling and language rejection, so translating them would stop testing that.
const pageHTML = `<!doctype html>
<html lang="es">
<head>
  <title>  Guía de   caché  </title>
  <meta name="description" content="Cómo cachear respuestas HTTP">
  <link rel="canonical" href="/guia/cache">
  <script>var secret = "must not appear";</script>
  <style>body { color: red; }</style>
</head>
<body>
  <nav><a href="/inicio">Home</a> <a href="/otra">Other</a></nav>
  <main>
    <h1>Caché HTTP</h1>
    <p>La caché reduce la <strong>carga</strong> del servidor.</p>
    <h2>Cabeceras</h2>
    <ul><li>Cache-Control</li><li>ETag</li></ul>
    <p>Fin del artículo.</p>
  </main>
  <footer>Copyright 2026</footer>
</body>
</html>`

func TestFromHTMLExtractsMainContent(t *testing.T) {
	d, err := FromHTML(mustURL(t, "https://docs.example.com/guia/cache?x=1"), strings.NewReader(pageHTML), now)
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Guía de caché" {
		t.Errorf("title = %q", d.Title)
	}
	if d.Description != "Cómo cachear respuestas HTTP" || d.Language != "es" {
		t.Errorf("description/lang = %q / %q", d.Description, d.Language)
	}
	if d.CanonicalURL != "https://docs.example.com/guia/cache" {
		t.Errorf("canonical = %q", d.CanonicalURL)
	}
	for _, bad := range []string{"secret", "color: red", "Home", "Copyright"} {
		if strings.Contains(d.Content, bad) {
			t.Errorf("the content must not include %q:\n%s", bad, d.Content)
		}
	}
	for _, good := range []string{"# Caché HTTP", "La caché reduce la carga del servidor.", "## Cabeceras", "- Cache-Control", "- ETag", "Fin del artículo."} {
		if !strings.Contains(d.Content, good) {
			t.Errorf("missing %q in:\n%s", good, d.Content)
		}
	}
	if d.ContentHash != ContentHash(d.Content) || d.Source != "html" {
		t.Errorf("hash/source = %q / %q", d.ContentHash, d.Source)
	}
}

func TestFromHTMLIgnoresCanonicalOfOtherHost(t *testing.T) {
	page := `<html><head><link rel="canonical" href="https://other.org/x"></head><body><p>hello</p></body></html>`
	d, _ := FromHTML(mustURL(t, "https://a.org/pagina"), strings.NewReader(page), now)
	if d.CanonicalURL != "https://a.org/pagina" {
		t.Errorf("a canonical from another site must not be used: %q", d.CanonicalURL)
	}
}

func TestFromMarkdownAndLinks(t *testing.T) {
	md := []byte("# Título del documento\n\nVer [la guía](guia/cache) y <https://otro.org/a>.\n\n[ancla](#seccion)")
	base := mustURL(t, "https://docs.example.com/inicio/")
	d := FromMarkdown(base, md, now)
	if d.Title != "Título del documento" || d.Source != "markdown" {
		t.Errorf("title/source = %q / %q", d.Title, d.Source)
	}
	links := MarkdownLinks(base, md)
	want := []string{"https://docs.example.com/inicio/guia/cache", "https://docs.example.com/inicio/#seccion", "https://otro.org/a"}
	if strings.Join(links, " ") != strings.Join(want, " ") {
		t.Errorf("links = %v\nwant %v", links, want)
	}
}

func TestNormalizeIsStable(t *testing.T) {
	cases := map[string]string{
		"  hola   mundo  ":                "hola mundo",
		"línea\r\nsegunda\n\n\n\ntercera": "línea\nsegunda\n\ntercera",
		"cafe\u0301":                      "café", // NFD -> NFC
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
	if Normalize(Normalize("a  b\n\n\nc")) != Normalize("a  b\n\n\nc") {
		t.Error("Normalize must be idempotent")
	}
}

func TestChunksHaveStableIDsAndHeadings(t *testing.T) {
	d := Document{ID: IDFor("https://a.org/x"), Content: "# Uno\n\nPárrafo uno.\n\n## Dos\n\nPárrafo dos.\n\nMás texto."}
	first := Chunks(d, 1000)
	second := Chunks(d, 1000)
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("chunks = %d / %d", len(first), len(second))
	}
	for i := range first {
		if first[i].ID != second[i].ID || first[i].Hash != second[i].Hash {
			t.Errorf("chunk %d changes between runs", i)
		}
	}

	// A new heading starts a new chunk.
	small := Chunks(d, 10)
	var sawDos bool
	for _, c := range small {
		if c.Heading == "Dos" {
			sawDos = true
		}
	}
	if !sawDos {
		t.Errorf("the chunk of '## Dos' does not have that heading: %+v", small)
	}

	// Another document produces different IDs even when the text is the same.
	other := Document{ID: IDFor("https://b.org/x"), Content: d.Content}
	if Chunks(other, 1000)[0].ID == first[0].ID {
		t.Error("chunk IDs must depend on the document")
	}
}

func TestChunksRespectSizeAndUTF8(t *testing.T) {
	long := strings.Repeat("ñandú ", 400) // many multibyte characters
	d := Document{ID: "x", Content: long}
	for _, c := range Chunks(d, 100) {
		if len(c.Text) > 100 {
			t.Errorf("chunk of %d bytes, maximum 100", len(c.Text))
		}
		if !strings.ContainsRune("ñandú ", []rune(c.Text)[0]) {
			t.Errorf("chunk with cut characters: %q", c.Text)
		}
	}
}

func TestNoContentNoChunks(t *testing.T) {
	if got := Chunks(Document{ID: "x", Content: "  \n\n  "}, 100); len(got) != 0 {
		t.Errorf("chunks = %v", got)
	}
}

func TestNormalizeLanguage(t *testing.T) {
	cases := map[string]string{
		"es":      "es",
		"es-MX":   "es",
		"EN_us":   "en",
		"  pt-BR": "pt",
		"zho":     "zho",
		"":        "",
		"e":       "",
		"español": "",
		"en1":     "",
		"1234":    "",
	}
	for raw, want := range cases {
		if got := NormalizeLanguage(raw); got != want {
			t.Errorf("NormalizeLanguage(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestFromHTMLReadsLanguageFromLangAttribute(t *testing.T) {
	page := `<!DOCTYPE html><html lang="es-MX"><head><title>Hola</title></head><body><main><p>Enough test text.</p></main></body></html>`
	doc, err := FromHTML(mustURL(t, "https://a.org/"), strings.NewReader(page), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Language != "es" {
		t.Errorf("Language = %q, want %q", doc.Language, "es")
	}
}
