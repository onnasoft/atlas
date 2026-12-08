// Package web contains the templates, the static assets and the landing page, embedded
// in the binary, so that Atlas is distributed as a single file.
package web

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
)

// Index is the public landing page at "/".
//
//go:embed index.html
var Index []byte

//go:embed templates static
var assets embed.FS

// pages has a set of templates per page. Each set parses the base layout and only
// the components it uses, so each page defines its own "body" block without conflicts.
var pages = map[string]*template.Template{}

func init() {
	pages["login"] = template.Must(template.ParseFS(assets,
		"templates/layouts/base.html",
		"templates/pages/login.html",
		"templates/partials/*.html",
	))

	pages["dashboard"] = template.Must(template.ParseFS(assets,
		"templates/layouts/base.html",
		"templates/pages/dashboard.html",
		"templates/components/*.html",
		"templates/partials/*.html",
	))

	pages["indexing"] = template.Must(template.ParseFS(assets,
		"templates/layouts/base.html",
		"templates/pages/indexing.html",
		"templates/components/*.html",
		"templates/partials/*.html",
	))

	pages["crawlers"] = template.Must(template.ParseFS(assets,
		"templates/layouts/base.html",
		"templates/pages/crawlers.html",
		"templates/components/*.html",
		"templates/partials/*.html",
	))

	pages["documents"] = template.Must(template.ParseFS(assets,
		"templates/layouts/base.html",
		"templates/pages/documents.html",
		"templates/components/*.html",
		"templates/partials/*.html",
	))

	pages["settings"] = template.Must(template.ParseFS(assets,
		"templates/layouts/base.html",
		"templates/pages/settings.html",
		"templates/components/*.html",
		"templates/partials/*.html",
	))

	pages["search"] = template.Must(template.ParseFS(assets,
		"templates/layouts/base.html",
		"templates/pages/search.html",
		"templates/components/*.html",
		"templates/partials/*.html",
	))

	pages["document"] = template.Must(template.ParseFS(assets,
		"templates/layouts/base.html",
		"templates/pages/document.html",
		"templates/components/*.html",
		"templates/partials/*.html",
	))

	pages["relevance"] = template.Must(template.ParseFS(assets,
		"templates/layouts/base.html",
		"templates/pages/relevance.html",
		"templates/components/*.html",
		"templates/partials/*.html",
	))
}

// Render runs the full page (base layout included) and returns the HTML.
func Render(page string, data any) ([]byte, error) {
	t, ok := pages[page]
	if !ok {
		return nil, fs.ErrNotExist
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "base", data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RenderPartial runs a fragment (a "define" template) of a page, without the layout.
// HTMX uses it to update only one part of the interface.
func RenderPartial(page, name string, data any) ([]byte, error) {
	t, ok := pages[page]
	if !ok {
		return nil, fs.ErrNotExist
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// StaticFS returns the static assets (css, js, images) rooted at static/.
func StaticFS() fs.FS {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
