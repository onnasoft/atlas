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
	Version     int
	ChunkCount  int
	DuplicateOf string
	UpdatedAt   time.Time
}

// ErrNotFound indica que el documento no está en el índice.
var ErrNotFound = errors.New("document not found")
