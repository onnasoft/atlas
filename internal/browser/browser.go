// Package browser asks the browser workers (browser-worker/) to render a page with its
// JavaScript. The request travels over NATS: the crawler does not execute JavaScript itself.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
)

// Renderer gets the HTML of a page after running its JavaScript.
type Renderer interface {
	Render(ctx context.Context, rawURL string) (Rendered, error)
}

// Rendered is the rendered page.
type Rendered struct {
	URL       string // URL final, tras redirecciones
	Status    int    // HTTP status code of the main navigation
	HTML      string
	Truncated bool // the worker truncated the HTML to its limit
}

// Failure is a failure the worker reports with a code (blocked, timeout, render_failed…).
type Failure struct {
	Code    string
	Message string
}

func (f *Failure) Error() string {
	return "navegador: " + f.Code + ": " + f.Message
}

// ErrNoWorker reports that no browser worker is listening on the subject.
var ErrNoWorker = errors.New("no browser workers available")

// Client is a Renderer that talks to the workers over NATS (request/reply).
type Client struct {
	nc      *nats.Conn
	subject string
	timeout time.Duration
}

// NewClient creates a client. timeout must be longer than the worker's maximum time, so the
// worker replies with its own error before the wait expires.
func NewClient(nc *nats.Conn, subject string, timeout time.Duration) *Client {
	return &Client{nc: nc, subject: subject, timeout: timeout}
}

type request struct {
	URL string `json:"url"`
}

type reply struct {
	OK        bool   `json:"ok"`
	URL       string `json:"url"`
	Status    int    `json:"status"`
	HTML      string `json:"html"`
	Truncated bool   `json:"truncated"`
	Code      string `json:"code"`
	Error     string `json:"error"`
}

// Render asks a worker for the rendered HTML of rawURL.
func (c *Client) Render(ctx context.Context, rawURL string) (Rendered, error) {
	body, err := json.Marshal(request{URL: rawURL})
	if err != nil {
		return Rendered{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	msg, err := c.nc.RequestWithContext(ctx, c.subject, body)
	if err != nil {
		if errors.Is(err, nats.ErrNoResponders) {
			return Rendered{}, ErrNoWorker
		}
		return Rendered{}, fmt.Errorf("request to the browser: %w", err)
	}

	var r reply
	if err := json.Unmarshal(msg.Data, &r); err != nil {
		return Rendered{}, fmt.Errorf("invalid browser response: %w", err)
	}
	if !r.OK {
		return Rendered{}, &Failure{Code: r.Code, Message: r.Error}
	}
	return Rendered{URL: r.URL, Status: r.Status, HTML: r.HTML, Truncated: r.Truncated}, nil
}
