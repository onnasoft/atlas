// Package browser pide a los workers de navegador (browser-worker/) que rendericen una página con su
// JavaScript. La petición viaja por NATS: el rastreador no ejecuta JavaScript por sí mismo.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
)

// Renderer obtiene el HTML de una página después de ejecutar su JavaScript.
type Renderer interface {
	Render(ctx context.Context, rawURL string) (Rendered, error)
}

// Rendered es la página renderizada.
type Rendered struct {
	URL       string // URL final, tras redirecciones
	Status    int    // código HTTP de la navegación principal
	HTML      string
	Truncated bool // el worker truncó el HTML a su límite
}

// Failure es un fallo que el worker informa con un código (blocked, timeout, render_failed…).
type Failure struct {
	Code    string
	Message string
}

func (f *Failure) Error() string {
	return "navegador: " + f.Code + ": " + f.Message
}

// ErrNoWorker indica que no hay ningún worker de navegador escuchando en el asunto.
var ErrNoWorker = errors.New("no hay workers de navegador disponibles")

// Client es un Renderer que habla con los workers por NATS (request/reply).
type Client struct {
	nc      *nats.Conn
	subject string
	timeout time.Duration
}

// NewClient crea un cliente. timeout debe ser mayor que el tiempo máximo del worker, para que el
// worker responda su propio error antes de que venza la espera.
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

// Render pide a un worker el HTML renderizado de rawURL.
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
		return Rendered{}, fmt.Errorf("petición al navegador: %w", err)
	}

	var r reply
	if err := json.Unmarshal(msg.Data, &r); err != nil {
		return Rendered{}, fmt.Errorf("respuesta del navegador no válida: %w", err)
	}
	if !r.OK {
		return Rendered{}, &Failure{Code: r.Code, Message: r.Error}
	}
	return Rendered{URL: r.URL, Status: r.Status, HTML: r.HTML, Truncated: r.Truncated}, nil
}
