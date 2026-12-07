package crawler

import (
	"io"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

// ExtractLinks devuelve los enlaces <a href> de un documento HTML, resueltos contra base.
// Respeta <base href>. Las URLs devueltas todavía no están normalizadas ni filtradas.
func ExtractLinks(base *url.URL, body io.Reader) []string {
	var links []string
	current := base
	z := html.NewTokenizer(body)

	for {
		if z.Next() == html.ErrorToken {
			return links
		}
		tok := z.Token()
		if tok.Type != html.StartTagToken && tok.Type != html.SelfClosingTagToken {
			continue
		}
		if tok.Data != "a" && tok.Data != "base" {
			continue
		}

		href, found := "", false
		for _, attr := range tok.Attr {
			if attr.Key == "href" {
				href, found = attr.Val, true
				break
			}
		}
		if !found {
			continue
		}
		ref, err := url.Parse(strings.TrimSpace(href))
		if err != nil {
			continue
		}
		resolved := current.ResolveReference(ref)

		if tok.Data == "base" {
			current = resolved
			continue
		}
		links = append(links, resolved.String())
	}
}
