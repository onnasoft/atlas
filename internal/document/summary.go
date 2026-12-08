package document

import (
	"errors"
	"time"
)

// Summary es la ficha de un documento descargado, tal como la guarda el índice de Atlas.
type Summary struct {
	ID          string
	URL         string
	Title       string
	Language    string // subetiqueta principal ("es"); vacío si la página no declara idioma
	Version     int
	ChunkCount  int
	DuplicateOf string
	UpdatedAt   time.Time
}

// ListFilter elige qué documentos listar: texto en la URL o el título, idioma y si se incluyen duplicados.
type ListFilter struct {
	Query             string
	Language          string // "" = todos los idiomas
	IncludeDuplicates bool
}

// ErrNotFound indica que el documento no está en el índice.
var ErrNotFound = errors.New("document not found")
