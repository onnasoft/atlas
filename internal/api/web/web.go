// Package web contiene las plantillas, los assets estáticos y la página de presentación embebidos
// en el binario, de modo que Atlas se distribuye como un único archivo.
package web

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
)

// Index es la página de presentación pública en "/".
//
//go:embed index.html
var Index []byte

//go:embed templates static
var assets embed.FS

// pages tiene un conjunto de plantillas por página. Cada conjunto parsea el layout base y solo
// los componentes que usa, así cada página define su propio bloque "body" sin conflictos.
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

// Render ejecuta la página completa (layout base incluido) y devuelve el HTML.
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

// RenderPartial ejecuta un fragmento (una plantilla "define") de una página, sin el layout.
// Lo usa HTMX para actualizar solo una parte de la interfaz.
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

// StaticFS devuelve los assets estáticos (css, js, imágenes) con la raíz en static/.
func StaticFS() fs.FS {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
