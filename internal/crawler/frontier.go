package crawler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/onnasoft/atlas/internal/logger"
)

const (
	// StreamName es el stream de JetStream que guarda la cola de URLs.
	StreamName = "ATLAS_CRAWL"
	// SubjectURLs es el subject donde se publican las URLs pendientes.
	SubjectURLs = "atlas.crawl.urls"

	consumerName = "atlas-crawler"
	ackWait      = 2 * time.Minute
	maxDeliver   = 5
)

// Task es una URL pendiente de procesar.
type Task struct {
	URL    string `json:"url"`    // ya normalizada
	Depth  int    `json:"depth"`  // saltos desde una semilla o un sitemap
	Source string `json:"source"` // "seed", "sitemap" o "link"
}

// Frontier es la cola de URLs pendientes sobre NATS JetStream. El stream es de tipo work queue:
// cada mensaje lo recibe un único worker y se borra al confirmarse.
//
// La deduplicación en memoria cubre una sola ejecución; JetStream además descarta duplicados
// durante su ventana de Nats-Msg-Id (2 minutos por defecto). La persistencia de las URLs vistas
// llegará con PostgreSQL en la fase 2.
type Frontier struct {
	js   jetstream.JetStream
	mu   sync.Mutex
	seen map[string]struct{}
}

// NewFrontier crea o actualiza el stream de la cola en el servidor NATS conectado por nc.
func NewFrontier(ctx context.Context, nc *nats.Conn) (*Frontier, error) {
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, err
	}
	_, err = js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      StreamName,
		Subjects:  []string{SubjectURLs},
		Retention: jetstream.WorkQueuePolicy,
	})
	if err != nil {
		return nil, fmt.Errorf("stream %s: %w", StreamName, err)
	}
	return &Frontier{js: js, seen: make(map[string]struct{})}, nil
}

// Enqueue publica t si su URL no se había encolado en esta ejecución. Devuelve false si ya estaba.
// t.URL debe venir normalizada con Normalize.
func (f *Frontier) Enqueue(ctx context.Context, t Task) (bool, error) {
	f.mu.Lock()
	if _, ok := f.seen[t.URL]; ok {
		f.mu.Unlock()
		return false, nil
	}
	f.seen[t.URL] = struct{}{}
	f.mu.Unlock()

	data, err := json.Marshal(t)
	if err != nil {
		f.forget(t.URL)
		return false, err
	}
	sum := sha256.Sum256([]byte(t.URL))
	if _, err := f.js.Publish(ctx, SubjectURLs, data, jetstream.WithMsgID(hex.EncodeToString(sum[:]))); err != nil {
		f.forget(t.URL)
		return false, fmt.Errorf("publicar %s: %w", t.URL, err)
	}
	return true, nil
}

func (f *Frontier) forget(url string) {
	f.mu.Lock()
	delete(f.seen, url)
	f.mu.Unlock()
}

// Consume entrega las tareas a handle con 'workers' goroutines hasta que ctx termine.
// Si handle devuelve error, el mensaje se vuelve a entregar (hasta maxDeliver veces).
func (f *Frontier) Consume(ctx context.Context, workers int, handle func(context.Context, Task) error) error {
	if workers < 1 {
		workers = 1
	}
	cons, err := f.js.CreateOrUpdateConsumer(ctx, StreamName, jetstream.ConsumerConfig{
		Durable:       consumerName,
		FilterSubject: SubjectURLs,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       ackWait,
		MaxDeliver:    maxDeliver,
		MaxAckPending: workers * 2,
	})
	if err != nil {
		return fmt.Errorf("consumidor: %w", err)
	}

	jobs := make(chan jetstream.Msg)
	for i := 0; i < workers; i++ {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case msg := <-jobs:
					f.process(ctx, msg, handle)
				}
			}
		}()
	}

	cc, err := cons.Consume(func(msg jetstream.Msg) {
		select {
		case jobs <- msg:
		case <-ctx.Done():
			msg.Nak()
		}
	})
	if err != nil {
		return err
	}
	defer cc.Stop()

	<-ctx.Done()
	return nil
}

func (f *Frontier) process(ctx context.Context, msg jetstream.Msg, handle func(context.Context, Task) error) {
	var t Task
	if err := json.Unmarshal(msg.Data(), &t); err != nil {
		logger.Default.Error("tarea inválida descartada: ", err)
		msg.Term()
		return
	}
	if err := handle(ctx, t); err != nil {
		logger.Default.With("url", t.URL).Warning(fmt.Sprint("se reintentará: ", err))
		msg.Nak()
		return
	}
	msg.Ack()
}
