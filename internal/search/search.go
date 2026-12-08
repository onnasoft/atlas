// Package search defines Atlas's search result model. It is independent of the backend:
// the storage (today Cloudflare D1 and Vectorize) translates its responses into these types.
package search

// Query is a text search with filters and pagination.
type Query struct {
	Text      string // palabras y frases entre comillas
	Limit     int    // 1 a 50
	Offset    int    // 0 a 10000
	Source    string // "html", "markdown" or empty for all
	URLPrefix string // only URLs that start like this; empty for all
	Language  string // primary subtag ("es", "en"); empty for all
}

// Hit is a matching chunk, with the document it belongs to.
type Hit struct {
	DocumentID string  `json:"document_id"`
	ChunkID    string  `json:"chunk_id,omitempty"`
	URL        string  `json:"url"`
	Title      string  `json:"title"`
	Heading    string  `json:"heading,omitempty"`
	Ordinal    int     `json:"ordinal,omitempty"`
	Language   string  `json:"language,omitempty"`
	Snippet    string  `json:"snippet"` // chunk with <mark> around the terms; not escaped
	Score      float64 `json:"score"`   // higher is better; the scale depends on the backend
}

// Page is a page of results.
type Page struct {
	Hits   []Hit `json:"results"`
	Total  int   `json:"total"`
	Limit  int   `json:"limit"`
	Offset int   `json:"offset"`
}
