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

// Response is what the fetcher returns after downloading a URL.
type Response struct {
	URL          *url.URL // URL final, tras redirecciones
	StatusCode   int
	ContentType  string
	ETag         string
	LastModified string
	Body         []byte // truncado a maxBody bytes
}

// Fetcher makes HTTP requests with an identifiable User-Agent, a maximum time and a bounded body size.
type Fetcher struct {
	client    *http.Client
	userAgent string
	maxBody   int64
}

// NewFetcher creates a fetcher that identifies itself with userAgent.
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

// Get downloads rawURL. An error here is a network or transport error; an HTTP error status is not.
func (f *Fetcher) Get(ctx context.Context, rawURL string) (*Response, error) {
	return f.GetConditional(ctx, rawURL, "", "")
}

// GetConditional downloads rawURL sending the validators of the previous download. With a previous ETag or
// modification date, the server can answer 304 Not Modified with no body.
func (f *Fetcher) GetConditional(ctx context.Context, rawURL, etag, lastModified string) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", f.userAgent)
	// Markdown is preferred when the site offers it (content negotiation); otherwise HTML.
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

// HostLimiter spaces the requests to each host with a minimum interval between them.
type HostLimiter struct {
	mu   sync.Mutex
	next map[string]time.Time
}

// NewHostLimiter creates a limiter with no pending waits.
func NewHostLimiter() *HostLimiter {
	return &HostLimiter{next: make(map[string]time.Time)}
}

// Wait blocks until host can receive another request, separated by at least delay.
// It returns ctx's error if it is cancelled first.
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
