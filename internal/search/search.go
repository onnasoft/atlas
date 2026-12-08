// Package search define el modelo de resultados de búsqueda de Atlas. Es independiente del backend:
// el almacenamiento (hoy Cloudflare D1 y Vectorize) traduce sus respuestas a estos tipos.
package search

// Query es una búsqueda de texto con filtros y paginación.
type Query struct {
	Text      string // palabras y frases entre comillas
	Limit     int    // 1 a 50
	Offset    int    // 0 a 10000
	Source    string // "html", "markdown" o vacío para todos
	URLPrefix string // solo URLs que empiezan así; vacío para todas
	Language  string // subetiqueta principal ("es", "en"); vacío para todos
}

// Hit es un fragmento que coincide, con el documento al que pertenece.
type Hit struct {
	DocumentID string  `json:"document_id"`
	ChunkID    string  `json:"chunk_id,omitempty"`
	URL        string  `json:"url"`
	Title      string  `json:"title"`
	Heading    string  `json:"heading,omitempty"`
	Ordinal    int     `json:"ordinal,omitempty"`
	Language   string  `json:"language,omitempty"`
	Snippet    string  `json:"snippet"` // fragmento con <mark> alrededor de los términos; sin escapar
	Score      float64 `json:"score"`   // mayor es mejor; la escala depende del backend
}

// Page es una página de resultados.
type Page struct {
	Hits   []Hit `json:"results"`
	Total  int   `json:"total"`
	Limit  int   `json:"limit"`
	Offset int   `json:"offset"`
}
