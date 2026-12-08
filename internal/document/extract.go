package document

import (
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// skipTags son elementos cuyo texto no forma parte del contenido: scripts, estilos, navegación, pies.
var skipTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "template": true, "svg": true,
	"iframe": true, "nav": true, "footer": true, "aside": true, "form": true,
	"button": true, "select": true, "option": true, "textarea": true,
}

// blockTags separan párrafos.
var blockTags = map[string]bool{
	"p": true, "div": true, "section": true, "article": true, "main": true, "header": true,
	"ul": true, "ol": true, "dl": true, "dt": true, "dd": true, "table": true, "tr": true,
	"blockquote": true, "pre": true, "figure": true, "figcaption": true, "hr": true,
}

// FromHTML extrae título, descripción, idioma, URL canónica y el texto principal de una página HTML.
// Usa <main>, o <article>, o <body>, en ese orden, y descarta navegación, pies y scripts.
func FromHTML(pageURL *url.URL, body io.Reader, fetchedAt time.Time) (Document, error) {
	root, err := html.Parse(body)
	if err != nil {
		return Document{}, err
	}

	doc := Document{
		URL:       pageURL.String(),
		Source:    "html",
		FetchedAt: fetchedAt,
	}
	if htmlEl := findElement(root, "html"); htmlEl != nil {
		doc.Language = strings.TrimSpace(attr(htmlEl, "lang"))
	}
	if t := findElement(root, "title"); t != nil {
		doc.Title = collapse(textOf(t))
	}
	doc.Description = collapse(metaContent(root, "description"))
	doc.CanonicalURL = canonicalHref(root, pageURL)

	scope := findElement(root, "main")
	if scope == nil {
		scope = findElement(root, "article")
	}
	if scope == nil {
		scope = findElement(root, "body")
	}
	if scope == nil {
		scope = root
	}
	if doc.Title == "" {
		if h1 := findElement(scope, "h1"); h1 != nil {
			doc.Title = collapse(textOf(h1))
		}
	}

	var b strings.Builder
	renderNode(scope, &b)
	doc.Content = truncate(Normalize(b.String()), MaxContentBytes)
	doc.ContentHash = ContentHash(doc.Content)
	return doc, nil
}

// FromMarkdown toma una respuesta text/markdown como documento. El título es el primer encabezado de nivel 1.
func FromMarkdown(pageURL *url.URL, body []byte, fetchedAt time.Time) Document {
	content := truncate(Normalize(string(body)), MaxContentBytes)
	doc := Document{
		URL:       pageURL.String(),
		Source:    "markdown",
		Content:   content,
		FetchedAt: fetchedAt,
	}
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "# ") {
			doc.Title = strings.TrimSpace(strings.TrimPrefix(line, "# "))
			break
		}
	}
	doc.ContentHash = ContentHash(doc.Content)
	return doc
}

var (
	mdInlineLink = regexp.MustCompile(`\]\(\s*<?([^)\s>]+)`)
	mdAutoLink   = regexp.MustCompile(`<(https?://[^>\s]+)>`)
)

// MarkdownLinks devuelve los enlaces de un documento Markdown, resueltos contra base.
func MarkdownLinks(base *url.URL, body []byte) []string {
	var out []string
	add := func(raw string) {
		ref, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			return
		}
		out = append(out, base.ResolveReference(ref).String())
	}
	for _, m := range mdInlineLink.FindAllSubmatch(body, -1) {
		add(string(m[1]))
	}
	for _, m := range mdAutoLink.FindAllSubmatch(body, -1) {
		add(string(m[1]))
	}
	return out
}

func renderNode(n *html.Node, b *strings.Builder) {
	switch n.Type {
	case html.TextNode:
		b.WriteString(" ")
		b.WriteString(collapse(n.Data))
		b.WriteString(" ")
		return
	case html.ElementNode:
		if skipTags[n.Data] {
			return
		}
		if lvl := headingLevel(n.Data); lvl > 0 {
			b.WriteString("\n\n" + strings.Repeat("#", lvl) + " ")
			renderChildren(n, b)
			b.WriteString("\n\n")
			return
		}
		switch {
		case n.Data == "br":
			b.WriteString("\n")
			return
		case n.Data == "li":
			b.WriteString("\n- ")
			renderChildren(n, b)
			b.WriteString("\n")
			return
		case blockTags[n.Data]:
			b.WriteString("\n\n")
			renderChildren(n, b)
			b.WriteString("\n\n")
			return
		}
	}
	renderChildren(n, b)
}

func renderChildren(n *html.Node, b *strings.Builder) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		renderNode(c, b)
	}
}

func headingLevel(tag string) int {
	switch tag {
	case "h1":
		return 1
	case "h2":
		return 2
	case "h3":
		return 3
	case "h4":
		return 4
	case "h5":
		return 5
	case "h6":
		return 6
	}
	return 0
}

// findElement devuelve el primer elemento con ese nombre en orden de documento, o nil.
func findElement(n *html.Node, name string) *html.Node {
	if n.Type == html.ElementNode && n.Data == name {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findElement(c, name); found != nil {
			return found
		}
	}
	return nil
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
			b.WriteString(" ")
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && skipTags[c.Data] {
				continue
			}
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func collapse(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func metaContent(root *html.Node, name string) string {
	var walk func(*html.Node) string
	walk = func(n *html.Node) string {
		if n.Type == html.ElementNode && n.Data == "meta" && strings.EqualFold(attr(n, "name"), name) {
			return attr(n, "content")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if v := walk(c); v != "" {
				return v
			}
		}
		return ""
	}
	return walk(root)
}

// canonicalHref devuelve la URL canónica declarada, resuelta, si está en el mismo host que la página.
// Una canonical que apunta a otro sitio se ignora para que una página no reclame la identidad de otra.
func canonicalHref(root *html.Node, pageURL *url.URL) string {
	var walk func(*html.Node) string
	walk = func(n *html.Node) string {
		if n.Type == html.ElementNode && n.Data == "link" && strings.Contains(strings.ToLower(attr(n, "rel")), "canonical") {
			return attr(n, "href")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if v := walk(c); v != "" {
				return v
			}
		}
		return ""
	}
	href := strings.TrimSpace(walk(root))
	if href == "" {
		return pageURL.String()
	}
	ref, err := url.Parse(href)
	if err != nil {
		return pageURL.String()
	}
	resolved := pageURL.ResolveReference(ref)
	if !strings.EqualFold(resolved.Hostname(), pageURL.Hostname()) {
		return pageURL.String()
	}
	return resolved.String()
}
