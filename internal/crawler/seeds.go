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

// seedBucket es el bucket de NATS KV donde se guardan las semillas.
const seedBucket = "ATLAS_CRAWL_SEEDS"

var (
	// ErrInvalidSeed indica que la URL no es http(s) o no tiene host.
	ErrInvalidSeed = errors.New("URL no válida: usa una URL http o https con host")
	// ErrSeedExists indica que el host ya tiene una semilla.
	ErrSeedExists = errors.New("el host ya está en el alcance del rastreo")
	// ErrSeedNotFound indica que el host no tiene semilla.
	ErrSeedNotFound = errors.New("el host no está en el alcance del rastreo")
)

// Seed es un host del alcance del rastreo y la URL por la que empezó.
type Seed struct {
	Host    string    `json:"host"`
	URL     string    `json:"url"`
	AddedAt time.Time `json:"added_at"`
}

// seedStore guarda las semillas en NATS KV para que sobrevivan a los reinicios.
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

// key convierte el host en una clave válida de KV (solo letras y dígitos admitidos por NATS).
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
