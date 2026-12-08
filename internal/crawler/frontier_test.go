package crawler

import (
	"context"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/natstest"
)

func TestFrontierEntregaIntentos(t *testing.T) {
	nc := natstest.Conn(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	f, err := NewFrontier(ctx, nc)
	if err != nil {
		t.Fatal(err)
	}
	task := Task{URL: "https://example.org/", Depth: 1, Source: "link", Attempt: 2}
	if err := f.Publish(ctx, task); err != nil {
		t.Fatal(err)
	}

	entregas := make(chan Task, 4)
	go func() {
		_ = f.Consume(ctx, 1, func(_ context.Context, t Task) error {
			entregas <- t
			return nil
		})
	}()
	select {
	case got := <-entregas:
		if got != task {
			t.Errorf("entregado %+v, quiero %+v", got, task)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("el intento no llegó al consumidor")
	}
}

func TestBackoffCrece(t *testing.T) {
	casos := map[int]time.Duration{
		1:  30 * time.Second,
		2:  time.Minute,
		3:  2 * time.Minute,
		4:  4 * time.Minute,
		9:  time.Hour, // tope
		50: time.Hour,
	}
	for intento, want := range casos {
		if got := Backoff(intento); got != want {
			t.Errorf("Backoff(%d) = %v, quiero %v", intento, got, want)
		}
	}
}

// Una revisita tiene el mismo URL e intento que el despacho anterior: debe entregarse igual y no
// descartarse como duplicado por la ventana de JetStream.
func TestFrontierNoDescartaRevisitas(t *testing.T) {
	nc := natstest.Conn(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	f, err := NewFrontier(ctx, nc)
	if err != nil {
		t.Fatal(err)
	}
	primero := Task{URL: "https://example.org/", Attempt: 1, Dispatch: "d1"}
	revisita := Task{URL: "https://example.org/", Attempt: 1, Dispatch: "d2"}
	for _, task := range []Task{primero, revisita} {
		if err := f.Publish(ctx, task); err != nil {
			t.Fatal(err)
		}
	}

	entregas := make(chan Task, 4)
	go func() {
		_ = f.Consume(ctx, 1, func(_ context.Context, t Task) error {
			entregas <- t
			return nil
		})
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-entregas:
		case <-time.After(5 * time.Second):
			t.Fatalf("solo llegaron %d de 2 despachos", i)
		}
	}
}
