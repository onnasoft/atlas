package crawler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Response es lo que devuelve el fetcher tras descargar una URL.
type Response struct {
	URL          *url.URL // URL final, tras redirecciones
	StatusCode   int
	ContentType  string
	ETag         string
	LastModified string
	Body         []byte // truncado a maxBody bytes
}

// Fetcher hace peticiones HTTP con User-Agent identificable, tiempo máximo y tamaño de cuerpo acotado.
type Fetcher struct {
	client    *http.Client
	userAgent string
	maxBody   int64
}

// NewFetcher crea un fetcher que se presenta con userAgent.
func NewFetcher(userAgent string) *Fetcher {
	return &Fetcher{
		client: &http.Client{
			Timeout: 20 * time.Second,
			CheckRedirect: func(_ *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("demasiadas redirecciones")
				}
				return nil
			},
		},
		userAgent: userAgent,
		maxBody:   5 << 20,
	}
}

// Get descarga rawURL. Un error aquí es de red o de transporte; un estado HTTP de error no lo es.
func (f *Fetcher) Get(ctx context.Context, rawURL string) (*Response, error) {
	return f.GetConditional(ctx, rawURL, "", "")
}

// GetConditional descarga rawURL enviando la validación de la descarga anterior. Con un ETag o una
// fecha de modificación previa, el servidor puede responder 304 Not Modified sin cuerpo.
func (f *Fetcher) GetConditional(ctx context.Context, rawURL, etag, lastModified string) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", f.userAgent)
	// Se prefiere Markdown cuando el sitio lo ofrece (negociación de contenido); si no, HTML.
	req.Header.Set("Accept", "text/markdown;q=1.0,text/html;q=0.9,application/xhtml+xml;q=0.9,application/xml;q=0.5,*/*;q=0.1")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastModified != "" {
		req.Header.Set("If-Modified-Since", lastModified)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, f.maxBody))
	if err != nil {
		return nil, err
	}
	return &Response{
		URL:          resp.Request.URL,
		StatusCode:   resp.StatusCode,
		ContentType:  resp.Header.Get("Content-Type"),
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		Body:         body,
	}, nil
}

// HostLimiter reparte las peticiones a cada host con un intervalo mínimo entre ellas.
type HostLimiter struct {
	mu   sync.Mutex
	next map[string]time.Time
}

// NewHostLimiter crea un limitador sin esperas pendientes.
func NewHostLimiter() *HostLimiter {
	return &HostLimiter{next: make(map[string]time.Time)}
}

// Wait bloquea hasta que host puede recibir otra petición, separadas al menos por delay.
// Devuelve el error de ctx si se cancela antes.
func (l *HostLimiter) Wait(ctx context.Context, host string, delay time.Duration) error {
	l.mu.Lock()
	now := time.Now()
	at := l.next[host]
	if at.Before(now) {
		at = now
	}
	l.next[host] = at.Add(delay)
	l.mu.Unlock()

	wait := at.Sub(now)
	if wait <= 0 {
		return nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
