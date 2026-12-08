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

// Rendering modes of a host. Empty means there is no decision yet.
const (
	modeStatic = "static" // the content is in the server HTML: it is not rendered
	modeJS     = "js"     // the content depends on JavaScript: it is always rendered
)

// minRenderGain is how much text rendering must add for a page to count as "depends on JS".
const minRenderGain = 200

// HostRender is a host's decision and its sample history.
type HostRender struct {
	Mode      string    // modeStatic, modeJS or empty
	Samples   int       // pages compared while the host is under observation
	JSVotes   int       // samples that did depend on JavaScript
	DecidedAt time.Time // when Mode was decided; zero if there is no decision
}

// HostRenders stores each host's decision. The real store is in the database.
type HostRenders interface {
	// Get returns the decision for host; an unknown host returns the zero value and is not an error.
	Get(ctx context.Context, host string) (HostRender, error)
	Save(ctx context.Context, host string, hr HostRender) error
}

// WithBrowser enables rendering with JavaScript. While a host is under observation, each page is
// rendered and compared with its original HTML; after probes samples, the host becomes static or js.
// A decision expires after reviseAfter and the host is observed again.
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

// looksRendered reports whether rendering adds so much text that the page depends on JavaScript.
func looksRendered(staticLen, renderedLen int) bool {
	return renderedLen-staticLen >= minRenderGain && renderedLen >= 2*staticLen
}

// expired reports whether a decision is no longer valid and the host must be observed again.
func (hr HostRender) expired(now time.Time, after time.Duration) bool {
	return hr.Mode != "" && !hr.DecidedAt.IsZero() && now.Sub(hr.DecidedAt) >= after
}

// decide turns the samples into a mode: js if most of them depended on JavaScript.
func decide(hr HostRender) string {
	if hr.JSVotes*2 > hr.Samples {
		return modeJS
	}
	return modeStatic
}

// hostRender returns the current decision for host. If it expired, it returns a host with no observations.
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

// renderPage asks the workers for the rendered HTML of u and turns it into a document. A failure is logged
// and returns ok=false: the page is processed with its original HTML.
func (c *Crawler) renderPage(ctx context.Context, u *url.URL, now time.Time) (document.Document, []string, bool) {
	rendered, err := c.browser.Render(ctx, u.String())
	if err != nil {
		if ctx.Err() == nil {
			logger.Default.With("url", u.String()).Warning("the browser did not render the page: " + err.Error())
		}
		return document.Document{}, nil, false
	}
	return extract(&Response{URL: u, StatusCode: 200, ContentType: "text/html; charset=utf-8",
		Body: []byte(rendered.HTML)}, now)
}

// pageContent decides which content is stored for a 200 HTML page: the original or the rendered one.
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

	// Observation: the page is rendered and compared. A browser failure does not count as a sample.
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

// renderUnchanged is used when the server answers 304: if the host depends on JavaScript, the content the
// script generates may have changed even though the HTML did not, so it is rendered anyway.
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
