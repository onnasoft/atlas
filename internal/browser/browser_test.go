package browser_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/onnasoft/atlas/internal/browser"
	"github.com/onnasoft/atlas/internal/natstest"
)

// responder atiende peticiones en subject con la función dada.
func responder(t *testing.T, nc *nats.Conn, subject string, fn func(req map[string]string) any) {
	t.Helper()
	sub, err := nc.Subscribe(subject, func(m *nats.Msg) {
		var req map[string]string
		_ = json.Unmarshal(m.Data, &req)
		out, _ := json.Marshal(fn(req))
		_ = m.Respond(out)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sub.Unsubscribe() })
}

func TestRenderDevuelveElHTMLDelWorker(t *testing.T) {
	nc := natstest.Conn(t)
	responder(t, nc, "atlas.test.render", func(req map[string]string) any {
		if req["url"] != "https://ejemplo.org/spa" {
			t.Errorf("url enviada = %q", req["url"])
		}
		return map[string]any{"ok": true, "url": "https://ejemplo.org/spa", "status": 200, "html": "<main>hola</main>", "truncated": false}
	})

	c := browser.NewClient(nc, "atlas.test.render", 5*time.Second)
	out, err := c.Render(t.Context(), "https://ejemplo.org/spa")
	if err != nil {
		t.Fatal(err)
	}
	if out.HTML != "<main>hola</main>" || out.Status != 200 {
		t.Errorf("respuesta = %+v", out)
	}
}

func TestRenderPropagaElCodigoDeFalloDelWorker(t *testing.T) {
	nc := natstest.Conn(t)
	responder(t, nc, "atlas.test.fallo", func(map[string]string) any {
		return map[string]any{"ok": false, "code": "blocked", "error": "destino no permitido"}
	})

	c := browser.NewClient(nc, "atlas.test.fallo", 5*time.Second)
	_, err := c.Render(t.Context(), "http://127.0.0.1/")
	var f *browser.Failure
	if !errors.As(err, &f) || f.Code != "blocked" {
		t.Fatalf("error = %v; quiero Failure con código blocked", err)
	}
}

func TestRenderSinWorkerDevuelveErrNoWorker(t *testing.T) {
	nc := natstest.Conn(t)
	c := browser.NewClient(nc, "atlas.nadie.escucha", 5*time.Second)
	_, err := c.Render(t.Context(), "https://ejemplo.org/")
	if !errors.Is(err, browser.ErrNoWorker) {
		t.Fatalf("error = %v; quiero ErrNoWorker", err)
	}
}

func TestRenderRespuestaMalFormadaEsError(t *testing.T) {
	nc := natstest.Conn(t)
	sub, err := nc.Subscribe("atlas.test.roto", func(m *nats.Msg) { _ = m.Respond([]byte("no json")) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sub.Unsubscribe() })

	c := browser.NewClient(nc, "atlas.test.roto", 5*time.Second)
	if _, err := c.Render(t.Context(), "https://ejemplo.org/"); err == nil {
		t.Fatal("una respuesta que no es JSON debe ser un error")
	}
}
