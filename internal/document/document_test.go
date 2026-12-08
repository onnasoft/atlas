package document

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

var ahora = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

const paginaHTML = `<!doctype html>
<html lang="es">
<head>
  <title>  Guía de   caché  </title>
  <meta name="description" content="Cómo cachear respuestas HTTP">
  <link rel="canonical" href="/guia/cache">
  <script>var secreto = "no debe aparecer";</script>
  <style>body { color: red; }</style>
</head>
<body>
  <nav><a href="/inicio">Inicio</a> <a href="/otra">Otra</a></nav>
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

func TestFromHTMLExtraeContenidoPrincipal(t *testing.T) {
	d, err := FromHTML(mustURL(t, "https://docs.example.com/guia/cache?x=1"), strings.NewReader(paginaHTML), ahora)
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
	for _, malo := range []string{"secreto", "color: red", "Inicio", "Copyright"} {
		if strings.Contains(d.Content, malo) {
			t.Errorf("el contenido no debe incluir %q:\n%s", malo, d.Content)
		}
	}
	for _, bueno := range []string{"# Caché HTTP", "La caché reduce la carga del servidor.", "## Cabeceras", "- Cache-Control", "- ETag", "Fin del artículo."} {
		if !strings.Contains(d.Content, bueno) {
			t.Errorf("falta %q en:\n%s", bueno, d.Content)
		}
	}
	if d.ContentHash != ContentHash(d.Content) || d.Source != "html" {
		t.Errorf("hash/source = %q / %q", d.ContentHash, d.Source)
	}
}

func TestFromHTMLIgnoraCanonicalDeOtroHost(t *testing.T) {
	page := `<html><head><link rel="canonical" href="https://otro.org/x"></head><body><p>hola</p></body></html>`
	d, _ := FromHTML(mustURL(t, "https://a.org/pagina"), strings.NewReader(page), ahora)
	if d.CanonicalURL != "https://a.org/pagina" {
		t.Errorf("una canonical de otro sitio no debe usarse: %q", d.CanonicalURL)
	}
}

func TestFromMarkdownYEnlaces(t *testing.T) {
	md := []byte("# Título del documento\n\nVer [la guía](guia/cache) y <https://otro.org/a>.\n\n[ancla](#seccion)")
	base := mustURL(t, "https://docs.example.com/inicio/")
	d := FromMarkdown(base, md, ahora)
	if d.Title != "Título del documento" || d.Source != "markdown" {
		t.Errorf("title/source = %q / %q", d.Title, d.Source)
	}
	links := MarkdownLinks(base, md)
	want := []string{"https://docs.example.com/inicio/guia/cache", "https://docs.example.com/inicio/#seccion", "https://otro.org/a"}
	if strings.Join(links, " ") != strings.Join(want, " ") {
		t.Errorf("enlaces = %v\nquiero %v", links, want)
	}
}

func TestNormalizeEsEstable(t *testing.T) {
	casos := map[string]string{
		"  hola   mundo  ":                "hola mundo",
		"línea\r\nsegunda\n\n\n\ntercera": "línea\nsegunda\n\ntercera",
		"cafe\u0301":                      "café", // NFD -> NFC
	}
	for in, want := range casos {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, quiero %q", in, got, want)
		}
	}
	if Normalize(Normalize("a  b\n\n\nc")) != Normalize("a  b\n\n\nc") {
		t.Error("Normalize debe ser idempotente")
	}
}

func TestChunksIDsEstablesYEncabezados(t *testing.T) {
	d := Document{ID: IDFor("https://a.org/x"), Content: "# Uno\n\nPárrafo uno.\n\n## Dos\n\nPárrafo dos.\n\nMás texto."}
	primera := Chunks(d, 1000)
	segunda := Chunks(d, 1000)
	if len(primera) == 0 || len(primera) != len(segunda) {
		t.Fatalf("chunks = %d / %d", len(primera), len(segunda))
	}
	for i := range primera {
		if primera[i].ID != segunda[i].ID || primera[i].Hash != segunda[i].Hash {
			t.Errorf("chunk %d cambia entre ejecuciones", i)
		}
	}

	// Un encabezado nuevo inicia un fragmento nuevo.
	pequeno := Chunks(d, 10)
	var sawDos bool
	for _, c := range pequeno {
		if c.Heading == "Dos" {
			sawDos = true
		}
	}
	if !sawDos {
		t.Errorf("el fragmento de '## Dos' no tiene ese encabezado: %+v", pequeno)
	}

	// Otro documento produce IDs distintos aunque el texto sea el mismo.
	otro := Document{ID: IDFor("https://b.org/x"), Content: d.Content}
	if Chunks(otro, 1000)[0].ID == primera[0].ID {
		t.Error("los IDs de fragmento deben depender del documento")
	}
}

func TestChunksRespetaTamanoYUTF8(t *testing.T) {
	largo := strings.Repeat("ñandú ", 400) // muchos caracteres multibyte
	d := Document{ID: "x", Content: largo}
	for _, c := range Chunks(d, 100) {
		if len(c.Text) > 100 {
			t.Errorf("fragmento de %d bytes, máximo 100", len(c.Text))
		}
		if !strings.ContainsRune("ñandú ", []rune(c.Text)[0]) {
			t.Errorf("fragmento con caracteres cortados: %q", c.Text)
		}
	}
}

func TestSinContenidoSinFragmentos(t *testing.T) {
	if got := Chunks(Document{ID: "x", Content: "  \n\n  "}, 100); len(got) != 0 {
		t.Errorf("chunks = %v", got)
	}
}

func TestNormalizeLanguage(t *testing.T) {
	casos := map[string]string{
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
	for raw, quiero := range casos {
		if got := NormalizeLanguage(raw); got != quiero {
			t.Errorf("NormalizeLanguage(%q) = %q, quiero %q", raw, got, quiero)
		}
	}
}

func TestFromHTMLLeeElIdiomaDelAtributoLang(t *testing.T) {
	page := `<!DOCTYPE html><html lang="es-MX"><head><title>Hola</title></head><body><main><p>Texto de prueba suficiente.</p></main></body></html>`
	doc, err := FromHTML(mustURL(t, "https://a.org/"), strings.NewReader(page), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Language != "es" {
		t.Errorf("Language = %q, quiero %q", doc.Language, "es")
	}
}
