package crawler

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// seedBucket is the NATS KV bucket where the seeds are stored.
const seedBucket = "ATLAS_CRAWL_SEEDS"

var (
	// ErrInvalidSeed reports that the URL is not http(s) or has no host.
	ErrInvalidSeed = errors.New("Invalid URL: use an http or https URL with a host")
	// ErrSeedExists reports that the host already has a seed.
	ErrSeedExists = errors.New("the host is already in the crawl scope")
	// ErrSeedNotFound reports that the host has no seed.
	ErrSeedNotFound = errors.New("the host is not in the crawl scope")
)

// Seed is a host in the crawl scope and the URL it started from.
type Seed struct {
	Host    string    `json:"host"`
	URL     string    `json:"url"`
	AddedAt time.Time `json:"added_at"`
}

// seedStore stores the seeds in NATS KV so they survive restarts.
type seedStore struct {
	kv jetstream.KeyValue
}

func newSeedStore(ctx context.Context, nc *nats.Conn) (*seedStore, error) {
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, err
	}
	kv, err := js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: seedBucket})
	if err != nil {
		return nil, err
	}
	return &seedStore{kv: kv}, nil
}

// key turns the host into a valid KV key (only letters and digits are accepted by NATS).
func (s *seedStore) key(host string) string {
	return hex.EncodeToString([]byte(host))
}

func (s *seedStore) create(ctx context.Context, seed Seed) error {
	data, err := json.Marshal(seed)
	if err != nil {
		return err
	}
	_, err = s.kv.Create(ctx, s.key(seed.Host), data)
	if errors.Is(err, jetstream.ErrKeyExists) {
		return ErrSeedExists
	}
	return err
}

func (s *seedStore) delete(ctx context.Context, host string) error {
	if _, err := s.kv.Get(ctx, s.key(host)); errors.Is(err, jetstream.ErrKeyNotFound) {
		return ErrSeedNotFound
	} else if err != nil {
		return err
	}
	return s.kv.Delete(ctx, s.key(host))
}

func (s *seedStore) list(ctx context.Context) ([]Seed, error) {
	keys, err := s.kv.Keys(ctx)
	if errors.Is(err, jetstream.ErrNoKeysFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	seeds := make([]Seed, 0, len(keys))
	for _, k := range keys {
		entry, err := s.kv.Get(ctx, k)
		if err != nil {
			return nil, err
		}
		var seed Seed
		if err := json.Unmarshal(entry.Value(), &seed); err != nil {
			return nil, err
		}
		seeds = append(seeds, seed)
	}
	return seeds, nil
}
