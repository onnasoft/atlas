package store_test

import (
	"testing"

	"github.com/onnasoft/atlas/internal/contract"
	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

// The PostgreSQL implementations must satisfy the contracts documented on crawler.CrawlState and
// document.Index.
func TestPostgresSatisfiesCrawlStateContract(t *testing.T) {
	contract.CrawlState(t, func(t testing.TB) crawler.CrawlState {
		return store.NewCrawlState(storetest.Pool(t))
	})
}

func TestPostgresSatisfiesDocumentIndexContract(t *testing.T) {
	contract.DocumentIndex(t, func(t testing.TB) document.Index {
		return store.NewDocuments(storetest.Pool(t))
	})
}
