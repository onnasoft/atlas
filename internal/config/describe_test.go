package config

import (
	"strings"
	"testing"
)

func TestSectionsNoMuestraSecretos(t *testing.T) {
	c := Config{StorageToken: "token-secret", DatabaseURL: "postgres://u:pass@h/db", NATSURL: "nats://u:other@h"}
	for _, sec := range c.Sections() {
		for _, row := range sec.Rows {
			for _, s := range []string{"token-secret", "pass", "other"} {
				if strings.Contains(row.Value, s) {
					t.Errorf("%s: the value %q is shown", row.Label, row.Value)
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
		t.Error("a set token must be marked as configured")
	}
}
