package crawler

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/onnasoft/atlas/internal/browser"
	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/logger"
)

// Modos de renderizado de un host. Vacío significa que todavía no hay decisión.
const (
	modeStatic = "static" // el contenido está en el HTML del servidor: no se renderiza
	modeJS     = "js"     // el contenido depende de JavaScript: se renderiza siempre
)

// minRenderGain es cuánto texto debe añadir el renderizado para que una página cuente como "depende de JS".
const minRenderGain = 200

// HostRender es la decisión de un host y su historial de muestras.
type HostRender struct {
	Mode      string    // modeStatic, modeJS o vacío
	Samples   int       // páginas comparadas mientras el host está en observación
	JSVotes   int       // muestras que sí dependían de JavaScript
	DecidedAt time.Time // cuándo se decidió Mode; cero si no hay decisión
}

// HostRenders guarda la decisión de cada host. El almacén real está en la base de datos.
type HostRenders interface {
	// Get devuelve la decisión de host; un host desconocido devuelve el valor cero y no es un error.
	Get(ctx context.Context, host string) (HostRender, error)
	Save(ctx context.Context, host string, hr HostRender) error
}

// WithBrowser activa la renderización con JavaScript. Mientras un host está en observación, cada página
// se renderiza y se compara con su HTML original; tras probes muestras, el host queda como static o js.
// Una decisión caduca tras reviseAfter y el host vuelve a observarse.
func WithBrowser(r browser.Renderer, modes HostRenders, probes int, reviseAfter time.Duration) Option {
	return func(c *Crawler) {
		if probes < 1 {
			probes = 3
		}
		if reviseAfter <= 0 {
			reviseAfter = 30 * 24 * time.Hour
		}
		c.browser = r
		c.hostRenders = modes
		c.probes = probes
		c.reviseAfter = reviseAfter
	}
}

// looksRendered indica si el renderizado añade tanto texto que la página depende de JavaScript.
func looksRendered(staticLen, renderedLen int) bool {
	return renderedLen-staticLen >= minRenderGain && renderedLen >= 2*staticLen
}

// expired indica si una decisión ya no vale y el host debe volver a observarse.
func (hr HostRender) expired(now time.Time, after time.Duration) bool {
	return hr.Mode != "" && !hr.DecidedAt.IsZero() && now.Sub(hr.DecidedAt) >= after
}

// decide convierte las muestras en un modo: js si la mayoría dependía de JavaScript.
func decide(hr HostRender) string {
	if hr.JSVotes*2 > hr.Samples {
		return modeJS
	}
	return modeStatic
}

// hostRender devuelve la decisión vigente de host. Si caducó, devuelve un host sin observaciones.
func (c *Crawler) hostRender(ctx context.Context, host string, now time.Time) (HostRender, error) {
	hr, err := c.hostRenders.Get(ctx, host)
	if err != nil {
		return HostRender{}, err
	}
	if hr.expired(now, c.reviseAfter) {
		return HostRender{}, nil
	}
	return hr, nil
}

// renderPage pide a los workers el HTML renderizado de u y lo convierte en documento. Un fallo se registra
// y devuelve ok=false: la página se procesa con su HTML original.
func (c *Crawler) renderPage(ctx context.Context, u *url.URL, now time.Time) (document.Document, []string, bool) {
	rendered, err := c.browser.Render(ctx, u.String())
	if err != nil {
		if ctx.Err() == nil {
			logger.Default.With("url", u.String()).Warning("el navegador no renderizó la página: " + err.Error())
		}
		return document.Document{}, nil, false
	}
	return extract(&Response{URL: u, StatusCode: 200, ContentType: "text/html; charset=utf-8",
		Body: []byte(rendered.HTML)}, now)
}

// pageContent decide qué contenido se guarda para una página HTML de 200: el original o el renderizado.
func (c *Crawler) pageContent(ctx context.Context, u *url.URL, resp *Response, now time.Time,
	doc document.Document, links []string, hasDoc bool) (document.Document, []string, bool, error) {
	if c.browser == nil || !isHTML(resp.ContentType) {
		return doc, links, hasDoc, nil
	}
	hr, err := c.hostRender(ctx, u.Host, now)
	if err != nil {
		return doc, links, hasDoc, err
	}
	switch hr.Mode {
	case modeStatic:
		return doc, links, hasDoc, nil
	case modeJS:
		if rdoc, rlinks, ok := c.renderPage(ctx, u, now); ok {
			return rdoc, rlinks, true, nil
		}
		return doc, links, hasDoc, nil
	}

	// Observación: se renderiza y se compara. Un fallo del navegador no cuenta como muestra.
	rdoc, rlinks, ok := c.renderPage(ctx, u, now)
	if !ok {
		return doc, links, hasDoc, nil
	}
	staticLen := 0
	if hasDoc {
		staticLen = len(strings.TrimSpace(doc.Content))
	}
	js := looksRendered(staticLen, len(strings.TrimSpace(rdoc.Content)))
	hr.Samples++
	if js {
		hr.JSVotes++
	}
	if hr.Samples >= c.probes {
		hr.Mode = decide(hr)
		hr.DecidedAt = now
	}
	if err := c.hostRenders.Save(ctx, u.Host, hr); err != nil {
		return doc, links, hasDoc, err
	}
	if js {
		return rdoc, rlinks, true, nil
	}
	return doc, links, hasDoc, nil
}

// renderUnchanged se usa cuando el servidor responde 304: si el host depende de JavaScript, el contenido
// que genera el script puede haber cambiado aunque el HTML no, así que se renderiza de todas formas.
func (c *Crawler) renderUnchanged(ctx context.Context, u *url.URL, now time.Time) (document.Document, []string, bool, error) {
	if c.browser == nil {
		return document.Document{}, nil, false, nil
	}
	hr, err := c.hostRender(ctx, u.Host, now)
	if err != nil {
		return document.Document{}, nil, false, err
	}
	if hr.Mode != modeJS {
		return document.Document{}, nil, false, nil
	}
	doc, links, ok := c.renderPage(ctx, u, now)
	return doc, links, ok, nil
}
