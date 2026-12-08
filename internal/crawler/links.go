package crawler

import (
	"io"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

// ExtractLinks returns the <a href> links of an HTML document, resolved against base.
// It honors <base href>. The returned URLs are not normalized or filtered yet.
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
