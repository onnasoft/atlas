package crawler

import (
	"encoding/xml"
	"io"
	"strings"
)

// maxSitemapURLs es el límite de URLs por archivo de sitemap que fija el protocolo.
const maxSitemapURLs = 50000

type sitemapLoc struct {
	Loc string `xml:"loc"`
}

type sitemapDocument struct {
	URLs     []sitemapLoc `xml:"url"`
	Sitemaps []sitemapLoc `xml:"sitemap"`
}

// ParseSitemap lee un <urlset> o un <sitemapindex> y devuelve las páginas y los sitemaps hijos.
// No descomprime sitemaps .xml.gz.
func ParseSitemap(r io.Reader) (pages, children []string, err error) {
	var doc sitemapDocument
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, nil, err
	}
	for i, u := range doc.URLs {
		if i >= maxSitemapURLs {
			break
		}
		if loc := strings.TrimSpace(u.Loc); loc != "" {
			pages = append(pages, loc)
		}
	}
	for _, s := range doc.Sitemaps {
		if loc := strings.TrimSpace(s.Loc); loc != "" {
			children = append(children, loc)
		}
	}
	return pages, children, nil
}
