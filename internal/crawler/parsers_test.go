package crawler

import (
	"bytes"
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestNormalize(t *testing.T) {
	casos := map[string]string{
		"HTTPS://Example.COM:443/a/../b/?z=1&a=2#frag": "https://example.com/b/?a=2&z=1",
		"http://example.com:80":                        "http://example.com/",
		"http://example.com:8080/x/":                   "http://example.com:8080/x/",
		"https://user:pw@example.com/p":                "https://example.com/p",
		"http://[::1]:9000/":                           "http://[::1]:9000/",
	}
	for in, want := range casos {
		u, err := Normalize(in)
		if err != nil {
			t.Errorf("Normalize(%q): error inesperado %v", in, err)
			continue
		}
		if got := u.String(); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeRejects(t *testing.T) {
	for _, in := range []string{"mailto:a@b.c", "javascript:void(0)", "/relativa", "ftp://x.org/a", ""} {
		if _, err := Normalize(in); err == nil {
			t.Errorf("Normalize(%q) should have failed", in)
		}
	}
}

const agentUA = "AtlasBot/0.1 (+https://example.org)"

func TestRobotsAllowed(t *testing.T) {
	r := ParseRobots(`
# comentario
User-agent: *
Disallow: /privado/
Allow: /privado/publico/
Disallow: /*.pdf$

User-agent: atlasbot
Disallow: /
Crawl-delay: 2

Sitemap: https://example.org/sitemap.xml
`)
	casos := []struct {
		target string
		want   bool
	}{
		{"/", false},  // the "atlasbot" group takes precedence over "*"
		{"/x", false}, // and blocks everything
	}
	for _, c := range casos {
		if got := r.Allowed(agentUA, c.target); got != c.want {
			t.Errorf("Allowed(atlasbot, %q) = %v, want %v", c.target, got, c.want)
		}
	}
	if d := r.CrawlDelay(agentUA); d != 2*time.Second {
		t.Errorf("CrawlDelay = %v, want 2s", d)
	}
	if !reflect.DeepEqual(r.Sitemaps, []string{"https://example.org/sitemap.xml"}) {
		t.Errorf("Sitemaps = %v", r.Sitemaps)
	}

	// With another agent the "*" group applies: the longest rule wins.
	other := "OtherBot/1.0"
	if !r.Allowed(other, "/privado/publico/a") {
		t.Error("the longer Allow must win over Disallow")
	}
	if r.Allowed(other, "/privado/secreto") {
		t.Error("/private/secret must be blocked for *")
	}
	if r.Allowed(other, "/docs/manual.pdf") {
		t.Error("the $ wildcard must block PDFs")
	}
	if !r.Allowed(other, "/docs/manual.pdf?v=2") {
		t.Error("$ only anchors at the end: with a query it must not block")
	}
}

func TestRobotsEmptyAndDisallowAll(t *testing.T) {
	if !ParseRobots("").Allowed(agentUA, "/cualquiera") {
		t.Error("empty robots.txt must allow everything")
	}
	if DisallowAll().Allowed(agentUA, "/") {
		t.Error("DisallowAll must block everything")
	}
}

func TestExtractLinks(t *testing.T) {
	base, _ := url.Parse("https://example.org/dir/pagina")
	html := `<html><head><base href="https://cdn.example.org/docs/"></head>
<body>
  <a href="intro.html">intro</a>
  <a href=" /root ">root</a>
  <a>no href</a>
  <a href="https://other.org/x#y">external</a>
  <link href="not-a-link.css">
</body></html>`

	got := ExtractLinks(base, bytes.NewReader([]byte(html)))
	want := []string{
		"https://cdn.example.org/docs/intro.html",
		"https://cdn.example.org/root",
		"https://other.org/x#y",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ExtractLinks = %v\nwant %v", got, want)
	}
}

func TestParseSitemap(t *testing.T) {
	urlset := `<?xml version="1.0"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>https://example.org/a</loc></url>
  <url><loc>  https://example.org/b  </loc></url>
</urlset>`
	pages, children, err := ParseSitemap(bytes.NewReader([]byte(urlset)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pages, []string{"https://example.org/a", "https://example.org/b"}) || len(children) != 0 {
		t.Errorf("urlset: pages=%v children=%v", pages, children)
	}

	index := `<sitemapindex>
  <sitemap><loc>https://example.org/s1.xml</loc></sitemap>
  <sitemap><loc>https://example.org/s2.xml</loc></sitemap>
</sitemapindex>`
	pages, children, err = ParseSitemap(bytes.NewReader([]byte(index)))
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 0 || !reflect.DeepEqual(children, []string{"https://example.org/s1.xml", "https://example.org/s2.xml"}) {
		t.Errorf("index: pages=%v children=%v", pages, children)
	}
}

func TestHostLimiterWaits(t *testing.T) {
	l := NewHostLimiter()
	ctx := t.Context()
	inicio := time.Now()
	for i := 0; i < 3; i++ {
		if err := l.Wait(ctx, "example.org", 50*time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	// The first one passes immediately; the next two wait 50 ms each.
	if d := time.Since(inicio); d < 100*time.Millisecond {
		t.Errorf("tres peticiones en %v; should take at least 100ms", d)
	}
}
