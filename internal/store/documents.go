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

// NewDocuments creates the document index on a pool already migrated with Open.
func NewDocuments(pool *pgxpool.Pool) *Documents {
	return &Documents{pool: pool}
}

var _ document.Index = (*Documents)(nil)

// Lookup decides the document's version without writing anything. A document is new if it does not exist, changes
// version if its hash changed, and is a duplicate if another document has the same hash.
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

	// It is only a duplicate of a document created before it. If the document already exists, it is the original
	// when it is the oldest of the group; so an original crawled again never points to its own duplicate.
	var dup string
	err = d.pool.QueryRow(ctx, `
		SELECT o.id FROM documents o
		  LEFT JOIN documents self ON self.id = $2
		 WHERE o.content_hash = $1 AND o.id <> $2
		   AND (self.id IS NULL OR (o.created_at, o.id) < (self.created_at, self.id))
		 ORDER BY o.created_at, o.id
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

// Commit stores the committed version of the document. It is idempotent: repeating it leaves the same state.
func (d *Documents) Commit(ctx context.Context, doc document.Document, rec document.Record) error {
	_, err := d.pool.Exec(ctx, `
		INSERT INTO documents (id, url, content_hash, version, duplicate_of, chunk_count, title, language, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now(), now())
		ON CONFLICT (id) DO UPDATE SET
		    language = EXCLUDED.language,
		    url = EXCLUDED.url,
		    content_hash = EXCLUDED.content_hash,
		    version = EXCLUDED.version,
		    duplicate_of = EXCLUDED.duplicate_of,
		    chunk_count = EXCLUDED.chunk_count,
		    title = EXCLUDED.title,
		    updated_at = now()`,
		doc.ID, doc.URL, doc.ContentHash, rec.Version, rec.DuplicateOf, len(doc.Chunks), doc.Title, doc.Language)
	return err
}

// Find returns the IDs of the documents downloaded from that URL.
func (d *Documents) Find(ctx context.Context, url string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT id FROM documents WHERE url = $1`, url)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Remove deletes the document from the index and stops marking as duplicates the ones that pointed to it.
// Duplicates were not sent to the storage, so there is no content to correct there.
func (d *Documents) Remove(ctx context.Context, id string) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
	if _, err := tx.Exec(ctx, `UPDATE documents SET duplicate_of = '' WHERE duplicate_of = $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM documents WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
