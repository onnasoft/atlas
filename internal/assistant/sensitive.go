package assistant

import (
	"regexp"
	"strings"
)

// sensitiveTerms mark content that must be reviewed by a person: prices, health, money, law and decisions
// that can change someone's life. The assistant does not suggest grades for them. The list is deliberately
// broad: a false positive only sends a result to a person, while a false negative would let the model
// judge content it should not.
var sensitiveTerms = []string{
	// prices and costs
	"price", "prices", "pricing", "cost", "costs", "fee", "fees", "quote", "quotes", "tariff", "tariffs",
	"precio", "precios", "costo", "costos", "tarifa", "tarifas", "cotización", "cotizacion", "cotizaciones",
	// health
	"medical", "medicine", "medicines", "medication", "dose", "dosage", "diagnosis", "symptom", "symptoms",
	"treatment", "clinical", "health",
	"médico", "medico", "medicamento", "medicamentos", "dosis", "diagnóstico", "diagnostico", "síntoma",
	"sintoma", "síntomas", "sintomas", "tratamiento", "clínico", "clinico", "salud",
	// money, law and life-changing decisions
	"tax", "taxes", "loan", "loans", "mortgage", "insurance", "pension", "investment", "invest", "legal",
	"lawsuit", "contract", "emergency", "pregnancy", "suicide",
	"impuesto", "impuestos", "préstamo", "prestamo", "hipoteca", "seguro", "seguros", "pensión", "pension",
	"inversión", "inversion", "demanda", "contrato", "emergencia", "embarazo", "suicidio",
}

var sensitivePattern = regexp.MustCompile(`(?i)\b(` + strings.Join(sensitiveTerms, "|") + `)\b`)

// Sensitive reports whether the text needs expert review, and the term that triggered it. An empty text is
// not sensitive; it simply has nothing to judge.
func Sensitive(text string) (bool, string) {
	m := sensitivePattern.FindString(text)
	if m == "" {
		return false, ""
	}
	return true, strings.ToLower(m)
}
