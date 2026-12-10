package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func llamaConfig() *Config {
	cfg := validConfig()
	cfg.Provider = ProviderLlamaCpp
	cfg.Ollama = OllamaConfig{} // ollama section is not required for llamacpp
	cfg.LlamaCpp = LlamaCppConfig{Endpoint: "http://localhost:8080", Model: "gemma", TimeoutSeconds: 60}
	return cfg
}

func TestValidate_LlamaCpp_OK(t *testing.T) {
	cfg := llamaConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.UsesLlamaCpp() || cfg.LLMTimeoutSeconds() != 60 {
		t.Errorf("UsesLlamaCpp=%v timeout=%d", cfg.UsesLlamaCpp(), cfg.LLMTimeoutSeconds())
	}
}

func TestValidate_DefaultProviderIsOllama(t *testing.T) {
	cfg := validConfig()
	if cfg.UsesLlamaCpp() || cfg.LLMTimeoutSeconds() != 30 {
		t.Errorf("default provider must be ollama; timeout=%d", cfg.LLMTimeoutSeconds())
	}
	cfg.Ollama.Endpoint = ""
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "ollama.endpoint") {
		t.Errorf("empty provider must still validate ollama: %v", err)
	}
}

func TestValidate_LlamaCpp_Missing(t *testing.T) {
	cases := map[string]func(*Config){
		"llamacpp.endpoint":        func(c *Config) { c.LlamaCpp.Endpoint = "" },
		"llamacpp.model":           func(c *Config) { c.LlamaCpp.Model = "" },
		"llamacpp.timeout_seconds": func(c *Config) { c.LlamaCpp.TimeoutSeconds = 0 },
		"<= 86400":                 func(c *Config) { c.LlamaCpp.TimeoutSeconds = MaxTimeoutSeconds + 1 },
		"llamacpp.max_tokens":      func(c *Config) { c.LlamaCpp.MaxTokens = -1 },
	}
	for want, mutate := range cases {
		cfg := llamaConfig()
		mutate(cfg)
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want error containing %q, got %v", want, err)
		}
	}
}

func TestValidate_UnknownProvider(t *testing.T) {
	cfg := validConfig()
	cfg.Provider = "vllm"
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "provider must be") {
		t.Errorf("got %v", err)
	}
}

func TestLoad_LlamaCppYAML(t *testing.T) {
	yml := `provider: llamacpp
llamacpp:
  endpoint: "http://HOST:8080"
  model: "gemma"
  timeout_seconds: 120
  max_tokens: 512
qdrant:
  endpoint: "http://q"
  collections: {knowledge: rm_knowledge}
embedder: {endpoint: "http://e", dim: 8}
server: {port: 1}
`
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.LlamaCpp.Model != "gemma" || cfg.LlamaCpp.MaxTokens != 512 {
		t.Errorf("llamacpp = %+v", cfg.LlamaCpp)
	}
}
