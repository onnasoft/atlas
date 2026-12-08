package store

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/onnasoft/atlas/internal/document"
)

// likeEscaper escapa los comodines de LIKE para que la búsqueda de texto sea literal.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// List devuelve una página de documentos, los más recientes primero. q filtra por URL o título.
// Sin includeDuplicates solo devuelve los originales, que son los que están en el almacenamiento.
// Devuelve además el total de coincidencias.
func (d *Documents) List(ctx context.Context, q string, includeDuplicates bool, limit, offset int) ([]document.Summary, int, error) {
	pattern := "%" + likeEscaper.Replace(strings.TrimSpace(q)) + "%"
	const where = `($1 = '%%' OR url ILIKE $1 OR title ILIKE $1) AND ($2 OR duplicate_of = '')`
	var total int
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM documents WHERE `+where, pattern, includeDuplicates).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, url, title, version, chunk_count, duplicate_of, updated_at
		  FROM documents WHERE `+where+`
		 ORDER BY updated_at DESC, id
		 LIMIT $3 OFFSET $4`, pattern, includeDuplicates, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []document.Summary
	for rows.Next() {
		var s document.Summary
		if err := rows.Scan(&s.ID, &s.URL, &s.Title, &s.Version, &s.ChunkCount, &s.DuplicateOf, &s.UpdatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}

// Counts devuelve cuántos documentos originales hay y cuántos son duplicados.
func (d *Documents) Counts(ctx context.Context) (originals, duplicates int, err error) {
	err = d.pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE duplicate_of = ''), COUNT(*) FILTER (WHERE duplicate_of <> '')
		  FROM documents`).Scan(&originals, &duplicates)
	return originals, duplicates, err
}

// Get devuelve la ficha de un documento, o document.ErrNotFound.
func (d *Documents) Get(ctx context.Context, id string) (document.Summary, error) {
	var s document.Summary
	err := d.pool.QueryRow(ctx, `
		SELECT id, url, title, version, chunk_count, duplicate_of, updated_at
		  FROM documents WHERE id = $1`, id).
		Scan(&s.ID, &s.URL, &s.Title, &s.Version, &s.ChunkCount, &s.DuplicateOf, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return document.Summary{}, document.ErrNotFound
	}
	return s, err
}
