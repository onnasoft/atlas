// Package document defines Atlas's content model: documents and chunks.
//
// It is independent of the storage backend and of the crawler. The types carry JSON tags
// so that any adapter (the atlas-storage service, PostgreSQL, an index) can use them without
// knowing about extraction.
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
	// DefaultChunkBytes is the target size of each chunk.
	DefaultChunkBytes = 1200
	// MaxContentBytes limits the content of a document; the excess is discarded.
	MaxContentBytes = 800_000
)

// Document is a processed page.
type Document struct {
	ID           string    `json:"id"`            // SHA-256 of the canonical URL: stable as long as the URL does not change
	URL          string    `json:"url"`           // normalized URL it was downloaded from
	CanonicalURL string    `json:"canonical_url"` // canonical URL declared by the page, or the downloaded URL
	Title        string    `json:"title"`
	Description  string    `json:"description,omitempty"`
	Language     string    `json:"language,omitempty"`
	Content      string    `json:"content"`      // texto normalizado en Markdown ligero
	ContentHash  string    `json:"content_hash"` // SHA-256 of the normalized content
	Source       string    `json:"source"`       // "html" or "markdown": the format it was extracted from
	FetchedAt    time.Time `json:"fetched_at"`
	Version      int       `json:"version"`                // version committed in the index; set by the crawler
	DuplicateOf  string    `json:"duplicate_of,omitempty"` // ID of the original if this content already exists at another URL
	Chunks       []Chunk   `json:"chunks"`
}

// Chunk is a fragment of a document's content.
type Chunk struct {
	ID         string `json:"id"` // SHA-256 of (document ID, position): stable
	DocumentID string `json:"document_id"`
	Ordinal    int    `json:"ordinal"` // position within the document, starting at 0
	Heading    string `json:"heading"` // last heading before the chunk
	Text       string `json:"text"`
	Hash       string `json:"hash"` // SHA-256 of the chunk text
}

// IDFor returns the identifier of a document from its already normalized canonical URL.
func IDFor(canonicalURL string) string {
	return sha256Hex(canonicalURL)
}

// ContentHash returns the hash of the already normalized content.
func ContentHash(content string) string {
	return sha256Hex(content)
}

// Normalize puts the text in a stable form: Unicode NFC, LF line breaks, spaces
// collapsed, no spaces at the edge of each line, and at most one consecutive blank line.
// Two extractions of the same content produce exactly the same text.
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

// Chunks splits the content into chunks of up to maxBytes bytes. The cuts fall between paragraphs;
// a longer paragraph is split at a character boundary. A heading always starts a chunk.
// The same document produces the same chunks and identifiers.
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

// splitLong splits a block that does not fit in maxBytes into pieces of at most maxBytes bytes,
// without cutting UTF-8 characters.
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

// truncate cuts s to at most max bytes, without splitting a character.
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

// Record is the result of querying the index for a document before storing it.
type Record struct {
	Version     int    // version the document will have once committed
	Changed     bool   // the content changed since the last committed version
	DuplicateOf string // ID of another document with the same content; empty if there is no duplicate
}

// Index stores which version of each document has been processed and detects duplicate content. Every
// implementation must satisfy the invariants documented here; internal/contract.DocumentIndex verifies them
// and must pass.
//
// Invariantes:
//   - Lookup writes nothing, and repeating it gives the same result.
//   - New document: Version 1 and Changed true. Hash different from the committed one: current Version + 1 and Changed
//     true. Mismo hash: Version actual y Changed false.
//   - DuplicateOf only points to another document with the same hash created earlier. An original never points to
//     itself.
//   - Commit is idempotent: repeating it leaves the same state.
//   - Find returns the IDs of the documents with that URL; empty if there are none.
//   - Remove is idempotent. Documents that pointed to the removed one stop having DuplicateOf.
type Index interface {
	Lookup(ctx context.Context, doc Document) (Record, error)
	Commit(ctx context.Context, doc Document, rec Record) error
	// Find returns the IDs of the stored documents with that download URL.
	Find(ctx context.Context, url string) ([]string, error)
	// Remove deletes a document from the index. It is idempotent.
	Remove(ctx context.Context, id string) error
}

// Sink receives the new or changed documents that must be stored in the storage.
// Invariant: Put and Delete are idempotent. Repeating them neither duplicates nor fails.
// internal/contract.Sink verifies this and must pass for every implementation.
type Sink interface {
	Put(ctx context.Context, doc Document) error
	Delete(ctx context.Context, id string) error
}

// NormalizeLanguage returns the primary subtag of a language code in lowercase: "es-MX" and
// "ES_mx" give "es". It returns empty if the value is not a basic 2- or 3-letter code.
func NormalizeLanguage(raw string) string {
	primary := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.IndexAny(primary, "-_"); i >= 0 {
		primary = primary[:i]
	}
	if len(primary) < 2 || len(primary) > 3 {
		return ""
	}
	for _, r := range primary {
		if r < 'a' || r > 'z' {
			return ""
		}
	}
	return primary
}
