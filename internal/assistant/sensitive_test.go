package assistant

import "testing"

func TestSensitiveDetectsExpertTopics(t *testing.T) {
	for _, text := range []string{
		"Odoo pricing plans for small teams",
		"Precios de la licencia anual",
		"Recommended dosage of the medicine",
		"Plan de tratamiento clínico",
		"Mortgage and loan terms",
		"Impuestos y declaraciones",
		"Emergency contact procedure",
	} {
		if ok, term := Sensitive(text); !ok || term == "" {
			t.Errorf("Sensitive(%q) = false; want true", text)
		}
	}
}

func TestSensitiveLetsOrdinaryTextThrough(t *testing.T) {
	for _, text := range []string{
		"cloud migration services",
		"taxonomy of web crawlers",
		"browser cache headers",
		"",
	} {
		if ok, _ := Sensitive(text); ok {
			t.Errorf("Sensitive(%q) = true; want false", text)
		}
	}
}
