// Package storetest crea bases de datos PostgreSQL temporales para las pruebas.
//
// Usa la variable ATLAS_TEST_DATABASE_URL, que apunta a un servidor PostgreSQL con permisos para
// crear y borrar bases de datos (por ejemplo el contenedor de `make postgres`). Si no está definida,
// las pruebas que la usan se omiten.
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

// Pool crea una base de datos nueva, la migra y devuelve su pool. La base se borra al terminar la prueba.
func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("ATLAS_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("define ATLAS_TEST_DATABASE_URL para ejecutar esta prueba")
	}
	ctx := context.Background()

	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	name := "atlas_test_" + hex.EncodeToString(buf)

	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal("conectando a PostgreSQL de pruebas:", err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal("creando base de pruebas:", err)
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
