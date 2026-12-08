package config

import (
	"strings"
	"testing"
)

func TestAssistantDisabledWithoutSettings(t *testing.T) {
	cfg, err := decode(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Assistant.Enabled || cfg.Assistant.SampleSize != 10 || cfg.Assistant.Queries != 30 {
		t.Errorf("assistant = %+v; want disabled with the default sample of 10 and 30 queries", cfg.Assistant)
	}
}

func TestAssistantEnabledWithAllSettings(t *testing.T) {
	cfg, err := decode([]byte(`
assistant:
  url: https://openrouter.ai/api/v1
  api_key: key
  model: free-model
`))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Assistant.Enabled || cfg.Assistant.URL != "https://openrouter.ai/api/v1" || cfg.Assistant.Model != "free-model" {
		t.Errorf("assistant = %+v", cfg.Assistant)
	}
}

func TestAssistantRequiresEveryField(t *testing.T) {
	_, err := decode([]byte("assistant:\n  url: https://openrouter.ai/api/v1\n"))
	if err == nil || !strings.Contains(err.Error(), "api_key") {
		t.Errorf("err = %v; want an error that names api_key", err)
	}
}
