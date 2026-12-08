package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/onnasoft/atlas/internal/document"
)

// Documents implementa document.Index sobre PostgreSQL.
type Documents struct {
	pool *pgxpool.Pool
}

// NewDocuments crea el índice de documentos sobre un pool ya migrado con Open.
func NewDocuments(pool *pgxpool.Pool) *Documents {
	return &Documents{pool: pool}
}

var _ document.Index = (*Documents)(nil)

// Lookup decide la versión del documento sin escribir nada. Un documento es nuevo si no existe, cambia
// de versión si su hash cambió y es duplicado si otro documento tiene el mismo hash.
func (d *Documents) Lookup(ctx context.Context, doc document.Document) (document.Record, error) {
	var version int
	var hash string
	err := d.pool.QueryRow(ctx,
		`SELECT version, content_hash FROM documents WHERE id = $1`, doc.ID).Scan(&version, &hash)

	var rec document.Record
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		rec = document.Record{Version: 1, Changed: true}
	case err != nil:
		return document.Record{}, err
	case hash != doc.ContentHash:
		rec = document.Record{Version: version + 1, Changed: true}
	default:
		rec = document.Record{Version: version}
	}

	var dup string
	err = d.pool.QueryRow(ctx, `
		SELECT id FROM documents
		 WHERE content_hash = $1 AND id <> $2
		 ORDER BY created_at, id
		 LIMIT 1`, doc.ContentHash, doc.ID).Scan(&dup)
	switch {
	case err == nil:
		rec.DuplicateOf = dup
	case errors.Is(err, pgx.ErrNoRows):
	default:
		return document.Record{}, err
	}
	return rec, nil
}

// Commit guarda la versión confirmada del documento. Es idempotente: repetirla deja el mismo estado.
func (d *Documents) Commit(ctx context.Context, doc document.Document, rec document.Record) error {
	_, err := d.pool.Exec(ctx, `
		INSERT INTO documents (id, url, content_hash, version, duplicate_of, chunk_count, title, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now(), now())
		ON CONFLICT (id) DO UPDATE SET
		    url = EXCLUDED.url,
		    content_hash = EXCLUDED.content_hash,
		    version = EXCLUDED.version,
		    duplicate_of = EXCLUDED.duplicate_of,
		    chunk_count = EXCLUDED.chunk_count,
		    title = EXCLUDED.title,
		    updated_at = now()`,
		doc.ID, doc.URL, doc.ContentHash, rec.Version, rec.DuplicateOf, len(doc.Chunks), doc.Title)
	return err
}
