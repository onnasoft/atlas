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

// documentsWhere filtra por texto, idioma y duplicados. Los parámetros son $1 (patrón LIKE),
// $2 (idioma, "" = todos) y $3 (incluir duplicados).
const documentsWhere = `($1 = '%%' OR url ILIKE $1 OR title ILIKE $1)
	AND ($2 = '' OR language = $2)
	AND ($3 OR duplicate_of = '')`

// List devuelve una página de documentos, los más recientes primero, y el total de coincidencias.
// Sin IncludeDuplicates solo devuelve los originales, que son los que están en el almacenamiento.
func (d *Documents) List(ctx context.Context, f document.ListFilter, limit, offset int) ([]document.Summary, int, error) {
	pattern := "%" + likeEscaper.Replace(strings.TrimSpace(f.Query)) + "%"
	args := []any{pattern, f.Language, f.IncludeDuplicates}
	var total int
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM documents WHERE `+documentsWhere, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, url, title, language, version, chunk_count, duplicate_of, updated_at
		  FROM documents WHERE `+documentsWhere+`
		 ORDER BY updated_at DESC, id
		 LIMIT $4 OFFSET $5`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []document.Summary
	for rows.Next() {
		var s document.Summary
		if err := rows.Scan(&s.ID, &s.URL, &s.Title, &s.Language, &s.Version, &s.ChunkCount, &s.DuplicateOf, &s.UpdatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}

// Languages devuelve los idiomas que aparecen en el índice, ordenados.
func (d *Documents) Languages(ctx context.Context) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT DISTINCT language FROM documents WHERE language <> '' ORDER BY language`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var lang string
		if err := rows.Scan(&lang); err != nil {
			return nil, err
		}
		out = append(out, lang)
	}
	return out, rows.Err()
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
		SELECT id, url, title, language, version, chunk_count, duplicate_of, updated_at
		  FROM documents WHERE id = $1`, id).
		Scan(&s.ID, &s.URL, &s.Title, &s.Language, &s.Version, &s.ChunkCount, &s.DuplicateOf, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return document.Summary{}, document.ErrNotFound
	}
	return s, err
}
