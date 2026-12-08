package crawler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/onnasoft/atlas/internal/logger"
)

const (
	// StreamName is the JetStream stream that stores the URL queue.
	StreamName = "ATLAS_CRAWL"
	// SubjectURLs is the subject where pending URLs are published.
	SubjectURLs = "atlas.crawl.urls"

	consumerName = "atlas-crawler"
	ackWait      = 2 * time.Minute
	maxDeliver   = 5
)

// Task is one dispatch of a URL. Dispatch identifies the dispatch: a worker that receives a Task from
// a dispatch that is no longer current discards it.
type Task struct {
	URL      string `json:"url"`      // already normalized
	Depth    int    `json:"depth"`    // hops from a seed or a sitemap
	Source   string `json:"source"`   // "seed", "sitemap" o "link"
	Attempt  int    `json:"attempt"`  // attempt number in CrawlState
	Dispatch string `json:"dispatch"` // unique identifier of the dispatch
}

// Frontier is the work queue on NATS JetStream. The stream is a work queue: each message is received by
// a single worker and deleted when acknowledged. The state of each URL does not live here: it lives in
// CrawlState; the queue only carries dispatched attempts.
type Frontier struct {
	js jetstream.JetStream
}

// NewFrontier creates or updates the queue stream on the NATS server connected through nc.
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
	return &Frontier{js: js}, nil
}

// Publish enqueues a dispatch. The message identifier includes the dispatch, so a legitimate revisit or
// retry is not discarded by JetStream's deduplication window.
func (f *Frontier) Publish(ctx context.Context, t Task) error {
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(t.URL + "#" + t.Dispatch))
	if _, err := f.js.Publish(ctx, SubjectURLs, data, jetstream.WithMsgID(hex.EncodeToString(sum[:]))); err != nil {
		return fmt.Errorf("publicar %s: %w", t.URL, err)
	}
	return nil
}

// Consume delivers the tasks to handle with 'workers' goroutines until ctx ends.
// If handle returns an error, the message is delivered again (up to maxDeliver times).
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
		logger.Default.Error("invalid task discarded: ", err)
		msg.Term()
		return
	}
	if err := handle(ctx, t); err != nil {
		logger.Default.With("url", t.URL).Warning(fmt.Sprint("will retry: ", err))
		msg.Nak()
		return
	}
	msg.Ack()
}
