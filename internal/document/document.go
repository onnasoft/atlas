// Package document define el modelo de contenido de Atlas: documentos y fragmentos (chunks).
//
// Es independiente del backend de almacenamiento y del rastreo. Los tipos llevan etiquetas JSON
// para que cualquier adaptador (el servicio atlas-storage, PostgreSQL, un índice) los use sin
// conocer la extracción.
package document

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	// DefaultChunkBytes es el tamaño objetivo de cada fragmento.
	DefaultChunkBytes = 1200
	// MaxContentBytes limita el contenido de un documento; lo que sobra se descarta.
	MaxContentBytes = 800_000
)

// Document es una página procesada.
type Document struct {
	ID           string    `json:"id"`            // SHA-256 de la URL canónica: estable mientras la URL no cambie
	URL          string    `json:"url"`           // URL normalizada por la que se descargó
	CanonicalURL string    `json:"canonical_url"` // URL canónica declarada por la página, o la URL descargada
	Title        string    `json:"title"`
	Description  string    `json:"description,omitempty"`
	Language     string    `json:"language,omitempty"`
	Content      string    `json:"content"`      // texto normalizado en Markdown ligero
	ContentHash  string    `json:"content_hash"` // SHA-256 del contenido normalizado
	Source       string    `json:"source"`       // "html" o "markdown": de qué formato se extrajo
	FetchedAt    time.Time `json:"fetched_at"`
	Version      int       `json:"version"`                // versión confirmada en el índice; la pone el rastreador
	DuplicateOf  string    `json:"duplicate_of,omitempty"` // ID del original si este contenido ya existe en otra URL
	Chunks       []Chunk   `json:"chunks"`
	// Embedding lo calcula Atlas justo antes de enviar el documento, con el modelo EmbeddingModel.
	Embedding      []float32 `json:"-"`
	EmbeddingModel string    `json:"embedding_model,omitempty"`
}

// embeddingChars limita el texto que se convierte en vector. El modelo solo ve sus primeros tokens.
const embeddingChars = 4000

// EmbeddingText es el texto que representa al documento en el espacio vectorial: título y contenido.
func (d Document) EmbeddingText() string {
	return truncate(strings.TrimSpace(d.Title+"\n"+d.Content), embeddingChars)
}

// Chunk es un fragmento del contenido de un documento.
type Chunk struct {
	ID         string `json:"id"` // SHA-256 de (ID del documento, posición): estable
	DocumentID string `json:"document_id"`
	Ordinal    int    `json:"ordinal"` // posición dentro del documento, desde 0
	Heading    string `json:"heading"` // último encabezado antes del fragmento
	Text       string `json:"text"`
	Hash       string `json:"hash"` // SHA-256 del texto del fragmento
}

// IDFor devuelve el identificador de un documento a partir de su URL canónica ya normalizada.
func IDFor(canonicalURL string) string {
	return sha256Hex(canonicalURL)
}

// ContentHash devuelve el hash del contenido ya normalizado.
func ContentHash(content string) string {
	return sha256Hex(content)
}

// Normalize deja el texto en una forma estable: Unicode NFC, saltos de línea LF, espacios
// repetidos colapsados, sin espacios al borde de cada línea y como máximo una línea en blanco seguida.
// Dos extracciones del mismo contenido producen exactamente el mismo texto.
func Normalize(s string) string {
	s = norm.NFC.String(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// Chunks parte el contenido en fragmentos de hasta maxBytes bytes. Los cortes caen entre párrafos;
// un párrafo más largo se parte en el límite de un carácter. Un encabezado siempre inicia un fragmento.
// El mismo documento produce los mismos fragmentos e identificadores.
func Chunks(d Document, maxBytes int) []Chunk {
	if maxBytes <= 0 {
		maxBytes = DefaultChunkBytes
	}

	var chunks []Chunk
	var heading string
	var cur strings.Builder
	flush := func() {
		text := strings.TrimSpace(cur.String())
		cur.Reset()
		if text == "" {
			return
		}
		ord := len(chunks)
		chunks = append(chunks, Chunk{
			ID:         sha256Hex(d.ID + "#" + strconv.Itoa(ord)),
			DocumentID: d.ID,
			Ordinal:    ord,
			Heading:    heading,
			Text:       text,
			Hash:       sha256Hex(text),
		})
	}

	for _, block := range strings.Split(d.Content, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		if isHeading(block) {
			flush()
			heading = strings.TrimSpace(strings.TrimLeft(block, "#"))
		}
		for _, piece := range splitLong(block, maxBytes) {
			if cur.Len() > 0 && cur.Len()+2+len(piece) > maxBytes {
				flush()
			}
			if cur.Len() > 0 {
				cur.WriteString("\n\n")
			}
			cur.WriteString(piece)
		}
	}
	flush()
	return chunks
}

func isHeading(block string) bool {
	return strings.HasPrefix(block, "#") && !strings.HasPrefix(block, "#!")
}

// splitLong parte un bloque que no cabe en maxBytes en trozos de como mucho maxBytes bytes,
// sin cortar caracteres UTF-8.
func splitLong(block string, maxBytes int) []string {
	if len(block) <= maxBytes {
		return []string{block}
	}
	var pieces []string
	for len(block) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(block[cut]) {
			cut--
		}
		if cut == 0 {
			cut = maxBytes
		}
		pieces = append(pieces, block[:cut])
		block = block[cut:]
	}
	if block != "" {
		pieces = append(pieces, block)
	}
	return pieces
}

// truncate corta s a como mucho max bytes, sin partir un carácter.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Record es el resultado de consultar el índice para un documento antes de guardarlo.
type Record struct {
	Version     int    // versión que tendrá el documento tras confirmarse
	Changed     bool   // el contenido cambió respecto a la última versión confirmada
	DuplicateOf string // ID de otro documento con el mismo contenido; vacío si no hay duplicado
}

// Index guarda qué versión de cada documento se ha procesado y detecta contenido duplicado.
// Lookup no escribe nada; Commit confirma la versión después de que el contenido se haya guardado.
type Index interface {
	Lookup(ctx context.Context, doc Document) (Record, error)
	Commit(ctx context.Context, doc Document, rec Record) error
	// Find devuelve los IDs de los documentos guardados con esa URL de descarga.
	Find(ctx context.Context, url string) ([]string, error)
	// Remove borra un documento del índice. Es idempotente.
	Remove(ctx context.Context, id string) error
}

// Sink recibe los documentos nuevos o cambiados que deben guardarse en el almacenamiento.
// Put y Delete deben ser idempotentes: repetirlos no duplica ni falla.
type Sink interface {
	Put(ctx context.Context, doc Document) error
	Delete(ctx context.Context, id string) error
}
