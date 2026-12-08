package document

import (
	"errors"
	"time"
)

// Summary is the record of a downloaded document, as Atlas's index stores it.
type Summary struct {
	ID          string
	URL         string
	Title       string
	Language    string // primary language subtag ("es"); empty if the page declares no language
	Version     int
	ChunkCount  int
	DuplicateOf string
	UpdatedAt   time.Time
}

// ListFilter chooses which documents to list: text in the URL or title, language, and whether duplicates are included.
type ListFilter struct {
	Query             string
	Language          string // "" = all languages
	IncludeDuplicates bool
}

// ErrNotFound reports that the document is not in the index.
var ErrNotFound = errors.New("document not found")
