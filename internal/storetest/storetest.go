// Package storetest creates temporary PostgreSQL databases for tests.
//
// It uses the ATLAS_TEST_DATABASE_URL variable, which points to a PostgreSQL server with permission to
// create and drop databases (for example the `make postgres` container). If it is not set,
// the tests that use it are skipped.
package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/onnasoft/atlas/internal/store"
)

// Pool creates a new database, migrates it and returns its pool. The database is dropped when the test ends.
func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("ATLAS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("set ATLAS_TEST_DATABASE_URL to run this test")
	}
	ctx := context.Background()

	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	name := "atlas_test_" + hex.EncodeToString(buf)

	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal("connecting to the test PostgreSQL:", err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal("creating the test database:", err)
	}
	admin.Close(ctx)

	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		pool.Close()
		admin, err := pgx.Connect(ctx, base)
		if err != nil {
			return
		}
		defer admin.Close(ctx)
		_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	return pool
}
