package storage_test

import (
	"testing"

	"github.com/onnasoft/atlas/internal/contract"
	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/storage"
	"github.com/onnasoft/atlas/internal/storagetest"
)

// The HTTP client must satisfy the storage contracts against the in-memory service.
func TestClientSatisfiesStorageProviderContract(t *testing.T) {
	contract.StorageProvider(t, func(t testing.TB) storage.Provider {
		srv := storagetest.Server(t, "token")
		return storage.New(srv.URL, "token")
	})
}

func TestClientSatisfiesSinkContract(t *testing.T) {
	contract.Sink(t, func(t testing.TB) document.Sink {
		srv := storagetest.Server(t, "token")
		return storage.New(srv.URL, "token")
	})
}
