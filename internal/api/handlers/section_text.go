package handlers

import (
	"bytes"
	"html"
	"html/template"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
)

// markdown renders the text of a section. Goldmark leaves raw HTML out, so the text cannot add tags.
var markdown = goldmark.New()

// unsafeURL matches a link or image address that a browser would run as script.
var unsafeURL = regexp.MustCompile(`(?i)\b(href|src)="\s*(javascript|vbscript|data):[^"]*"`)

// markdownHTML renders a text written in markdown as HTML, leaving out raw HTML and script links.
func markdownHTML(text string) template.HTML {
	var buf bytes.Buffer
	if err := markdown.Convert([]byte(text), &buf); err != nil {
		return template.HTML(html.EscapeString(text))
	}
	return template.HTML(unsafeURL.ReplaceAllString(buf.String(), `$1="#"`))
}

// sectionHTML renders the full text of a section as HTML. Without the text, it falls back to the search
// snippet, escaped, with its matches highlighted.
func sectionHTML(text, snippet string) template.HTML {
	if strings.TrimSpace(text) == "" {
		return highlight(snippet)
	}
	var buf bytes.Buffer
	if err := markdown.Convert([]byte(text), &buf); err != nil {
		return template.HTML(html.EscapeString(text))
	}
	out := unsafeURL.ReplaceAllString(buf.String(), `$1="#"`)
	return template.HTML(out)
}
