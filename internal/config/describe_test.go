package config

import (
	"strings"
	"testing"
)

func TestSectionsNoMuestraSecretos(t *testing.T) {
	c := Config{StorageToken: "token-secreto", DatabaseURL: "postgres://u:clave@h/db", NATSURL: "nats://u:otra@h"}
	for _, sec := range c.Sections() {
		for _, row := range sec.Rows {
			for _, s := range []string{"token-secreto", "clave", "otra"} {
				if strings.Contains(row.Value, s) {
					t.Errorf("%s: el valor %q se muestra", row.Label, row.Value)
				}
			}
		}
	}
	var found bool
	for _, sec := range c.Sections() {
		for _, row := range sec.Rows {
			if row.Label == "Storage token" && row.Value == "configured" {
				found = true
			}
		}
	}
	if !found {
		t.Error("el token definido debe marcarse como configured")
	}
}
