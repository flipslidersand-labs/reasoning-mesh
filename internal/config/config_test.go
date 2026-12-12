package config

import (
	"os"
	"strings"
	"testing"

	"github.com/flipslidersand-labs/reasoning-mesh/internal/knowledge"
)

func validConfig() *Config {
	return &Config{
		Ollama: OllamaConfig{
			Endpoint:       "http://localhost:11434",
			TimeoutSeconds: 30,
			Models:         map[string]string{"router": "qwen2.5:7b", "knowledge": "ornith:9b"},
		},
		Qdrant: QdrantConfig{
			Endpoint:    "http://localhost:6333",
			Collections: map[string]string{"knowledge": "rm_knowledge"},
		},
		Embedder: EmbedderConfig{Endpoint: "http://localhost:9092", Dim: 768},
		Server:   ServerConfig{Port: 8765},
		Scorer:   knowledge.DefaultScorerConfig(),
	}
}

func TestValidate_OK(t *testing.T) {
	if err := validConfig().Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidate_MissingOllamaEndpoint(t *testing.T) {
	cfg := validConfig()
	cfg.Ollama.Endpoint = ""
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for missing ollama.endpoint")
	}
	if !strings.Contains(err.Error(), "ollama.endpoint") {
		t.Errorf("error should mention ollama.endpoint: %v", err)
	}
}

func TestValidate_MissingQdrantEndpoint(t *testing.T) {
	cfg := validConfig()
	cfg.Qdrant.Endpoint = ""
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "qdrant.endpoint") {
		t.Errorf("expected qdrant.endpoint error, got %v", err)
	}
}

func TestValidate_MissingEmbedderEndpoint(t *testing.T) {
	cfg := validConfig()
	cfg.Embedder.Endpoint = ""
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "embedder.endpoint") {
		t.Errorf("expected embedder.endpoint error, got %v", err)
	}
}

func TestValidate_MissingServerPort(t *testing.T) {
	cfg := validConfig()
	cfg.Server.Port = 0
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "server.port") {
		t.Errorf("expected server.port error, got %v", err)
	}
}

func TestValidate_ZeroTimeout(t *testing.T) {
	cfg := validConfig()
	cfg.Ollama.TimeoutSeconds = 0
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "timeout_seconds") {
		t.Errorf("expected timeout_seconds error, got %v", err)
	}
}

func TestValidate_NegativeTimeout(t *testing.T) {
	cfg := validConfig()
	cfg.Ollama.TimeoutSeconds = -1
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "ollama.timeout_seconds") {
		t.Errorf("expected ollama.timeout_seconds error, got %v", err)
	}
}

func TestValidate_TimeoutUpperBound(t *testing.T) {
	cases := []struct {
		name string
		set  func(c *Config, v int)
	}{
		{"ollama.timeout_seconds", func(c *Config, v int) { c.Ollama.TimeoutSeconds = v }},
		{"qdrant.timeout_seconds", func(c *Config, v int) { c.Qdrant.TimeoutSeconds = v }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validConfig()
			tc.set(cfg, MaxTimeoutSeconds)
			if err := cfg.Validate(); err != nil {
				t.Errorf("upper bound itself should be accepted: %v", err)
			}
			cfg = validConfig()
			tc.set(cfg, MaxTimeoutSeconds+1)
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.name) {
				t.Errorf("expected %s error, got %v", tc.name, err)
			}
		})
	}
}

func TestValidate_MissingRouterModel(t *testing.T) {
	cfg := validConfig()
	cfg.Ollama.Models["router"] = ""
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "ollama.models.router") {
		t.Errorf("expected ollama.models.router error, got %v", err)
	}
}

func TestValidate_MissingKnowledgeModel(t *testing.T) {
	cfg := validConfig()
	cfg.Ollama.Models["knowledge"] = ""
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "ollama.models.knowledge") {
		t.Errorf("expected ollama.models.knowledge error, got %v", err)
	}
}

func TestValidate_MultipleErrors(t *testing.T) {
	cfg := &Config{}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected errors for empty config")
	}
	for _, field := range []string{"ollama.endpoint", "qdrant.endpoint", "embedder.endpoint", "server.port", "ollama.models.router", "ollama.models.knowledge"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("error should mention %s: %v", field, err)
		}
	}
}

func TestLoad_MissingFile(t *testing.T) {
	_, err := Load("/nonexistent/path/config.yaml")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
	if !strings.Contains(err.Error(), "/nonexistent/path/config.yaml") {
		t.Errorf("error should contain path: %v", err)
	}
}

func TestLoad_EnvExpansion(t *testing.T) {
	t.Setenv("TEST_API_KEY", "secret123")
	yaml := `
ollama:
  endpoint: "http://localhost:11434"
  timeout_seconds: 30
  models:
    router: "qwen2.5:7b"
    knowledge: "ornith:9b"
qdrant:
  endpoint: "http://localhost:6333"
embedder:
  endpoint: "http://localhost:9092"
  api_key: "${TEST_API_KEY}"
server:
  port: 8765
`
	f, err := os.CreateTemp(t.TempDir(), "config-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(yaml); err != nil {
		t.Fatal(err)
	}
	f.Close()

	cfg, err := Load(f.Name())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Embedder.APIKey != "secret123" {
		t.Errorf("expected api_key=secret123, got %q", cfg.Embedder.APIKey)
	}
}

func TestLoad_SizeLimit(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "big-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Write just over 1 MiB
	chunk := make([]byte, 1024)
	for i := range chunk {
		chunk[i] = 'x'
	}
	for i := 0; i < 1025; i++ {
		if _, err := f.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()

	_, err = Load(f.Name())
	if err == nil {
		t.Fatal("expected error for oversized file")
	}
	if !strings.Contains(err.Error(), "exceeds maximum") {
		t.Errorf("error should mention size limit: %v", err)
	}
}

// The scorer: section is decoded straight into knowledge.ScorerConfig (#210);
// guard the yaml tags so a rename cannot silently zero the parameters.
func TestLoad_ScorerSectionDecodesAllFields(t *testing.T) {
	path := t.TempDir() + "/config.yaml"
	y := "scorer:\n  alpha: 1.5\n  beta: 2.5\n  freshness_lambda: 0.03\n  task_boost: 1.7\n"
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := cfg.Scorer
	if s.Alpha != 1.5 || s.Beta != 2.5 || s.FreshnessLambda != 0.03 || s.TaskBoost != 1.7 {
		t.Fatalf("scorer = %+v, want 1.5/2.5/0.03/1.7", s)
	}
}

func TestLoad_QdrantAPIKeyFromEnv(t *testing.T) {
	t.Setenv("QDRANT_API_KEY", "k-from-env")
	path := t.TempDir() + "/config.yaml"
	if err := os.WriteFile(path, []byte("qdrant:\n  api_key: \"${QDRANT_API_KEY}\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Qdrant.APIKey != "k-from-env" {
		t.Fatalf("APIKey = %q, want k-from-env", cfg.Qdrant.APIKey)
	}
}

func loadScorerYAML(t *testing.T, y string) *Config {
	t.Helper()
	path := t.TempDir() + "/config.yaml"
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

// #274: omitting scorer: must yield defaults, not an all-zero config (NaN scores).
func TestLoad_ScorerOmittedUsesDefaults(t *testing.T) {
	cfg := loadScorerYAML(t, "server:\n  port: 1\n")
	if cfg.Scorer != knowledge.DefaultScorerConfig() {
		t.Fatalf("scorer = %+v, want defaults", cfg.Scorer)
	}
}

func TestLoad_ScorerPartialKeepsOtherDefaults(t *testing.T) {
	cfg := loadScorerYAML(t, "scorer:\n  alpha: 5\n")
	want := knowledge.DefaultScorerConfig()
	want.Alpha = 5
	if cfg.Scorer != want {
		t.Fatalf("scorer = %+v, want %+v", cfg.Scorer, want)
	}
}

func TestValidate_ScorerInvalid(t *testing.T) {
	cases := map[string]func(*Config){
		"scorer.alpha":            func(c *Config) { c.Scorer.Alpha = 0 },
		"scorer.beta":             func(c *Config) { c.Scorer.Beta = -1 },
		"scorer.freshness_lambda": func(c *Config) { c.Scorer.FreshnessLambda = -0.1 },
		"scorer.task_boost":       func(c *Config) { c.Scorer.TaskBoost = 0 },
	}
	for want, mut := range cases {
		cfg := validConfig()
		mut(cfg)
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
}

func TestValidate_ScorerZeroLambdaOK(t *testing.T) {
	cfg := validConfig()
	cfg.Scorer.FreshnessLambda = 0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("lambda=0 should be valid: %v", err)
	}
}

func TestValidate_EmbedderDimRequired(t *testing.T) {
	for _, dim := range []int{0, -1} {
		cfg := validConfig()
		cfg.Embedder.Dim = dim
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), "embedder.dim") {
			t.Errorf("dim=%d: expected embedder.dim error, got %v", dim, err)
		}
	}
}

func TestValidate_KnowledgeCollectionRequired(t *testing.T) {
	cfg := validConfig()
	delete(cfg.Qdrant.Collections, "knowledge")
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "qdrant.collections.knowledge") {
		t.Fatalf("expected qdrant.collections.knowledge error, got %v", err)
	}
}

// #273: unset ${VAR} must fail Load (names only, never values).
func TestLoad_UnsetEnvVarErrors(t *testing.T) {
	os.Unsetenv("RM_TEST_UNSET_A")
	os.Unsetenv("RM_TEST_UNSET_B")
	t.Setenv("RM_TEST_SET", "topsecretvalue")
	path := t.TempDir() + "/config.yaml"
	y := "# ${RM_TEST_IN_COMMENT}\nqdrant:\n  api_key: \"${RM_TEST_UNSET_A}\"\nembedder:\n  api_key: \"${RM_TEST_UNSET_B}${RM_TEST_SET}\"\n"
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected error for unset env vars")
	}
	msg := err.Error()
	for _, want := range []string{"unset env var(s)", "RM_TEST_UNSET_A", "RM_TEST_UNSET_B", path} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}
	for _, bad := range []string{"topsecretvalue", "RM_TEST_IN_COMMENT"} {
		if strings.Contains(msg, bad) {
			t.Errorf("error %q must not contain %q", msg, bad)
		}
	}
}

func TestLoad_EnvDefaultSyntax(t *testing.T) {
	os.Unsetenv("RM_TEST_UNSET_C")
	t.Setenv("RM_TEST_EMPTY", "")
	path := t.TempDir() + "/config.yaml"
	y := "qdrant:\n  api_key: \"${RM_TEST_UNSET_C:-}\"\nembedder:\n  api_key: \"${RM_TEST_UNSET_C:-dflt}\"\nserver:\n  host: \"${RM_TEST_EMPTY}\"\n"
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Qdrant.APIKey != "" || cfg.Embedder.APIKey != "dflt" || cfg.Server.Host != "" {
		t.Fatalf("got %q %q %q", cfg.Qdrant.APIKey, cfg.Embedder.APIKey, cfg.Server.Host)
	}
}

// #313: values with YAML-special or quoting characters must survive expansion,
// both for unquoted and quoted placeholders.
func TestLoad_EnvValuesWithSpecialCharsSurvive(t *testing.T) {
	cases := map[string]string{
		"hash":      "abc #def",
		"bang":      "!x",
		"tilde":     "~",
		"null":      "null",
		"quote":     `a"b`,
		"backslash": `a\b`,
		"mixed":     `"x" \ #y: z`,
	}
	for name, val := range cases {
		for _, quoted := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				t.Setenv("RM_TEST_SPECIAL", val)
				ph := "${RM_TEST_SPECIAL}"
				if quoted {
					ph = `"${RM_TEST_SPECIAL}"`
				}
				path := t.TempDir() + "/config.yaml"
				y := "qdrant:\n  api_key: " + ph + "\nembedder:\n  api_key: " + ph + "\n"
				if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
					t.Fatal(err)
				}
				cfg, err := Load(path)
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				if cfg.Qdrant.APIKey != val || cfg.Embedder.APIKey != val {
					t.Fatalf("got %q %q, want %q", cfg.Qdrant.APIKey, cfg.Embedder.APIKey, val)
				}
			})
		}
	}
}

func TestLoad_EnvExpandsMapValues(t *testing.T) {
	t.Setenv("RM_TEST_MODEL", "m:1b")
	path := t.TempDir() + "/config.yaml"
	y := "ollama:\n  models:\n    router: \"${RM_TEST_MODEL}\"\n"
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Ollama.Models["router"] != "m:1b" {
		t.Fatalf("got %q", cfg.Ollama.Models["router"])
	}
}

// Numeric fields must accept ${VAR} and ${VAR:-default}.
func TestLoad_EnvInNumericFields(t *testing.T) {
	os.Unsetenv("RM_TEST_UNSET_PORT")
	t.Setenv("RM_TEST_DIM", "768")
	path := t.TempDir() + "/config.yaml"
	y := "server:\n  port: ${RM_TEST_UNSET_PORT:-9000}\nembedder:\n  dim: ${RM_TEST_DIM}\nscorer:\n  alpha: ${RM_TEST_UNSET_PORT:-0.5}\n"
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Port != 9000 || cfg.Embedder.Dim != 768 || cfg.Scorer.Alpha != 0.5 {
		t.Fatalf("got port=%d dim=%d alpha=%v", cfg.Server.Port, cfg.Embedder.Dim, cfg.Scorer.Alpha)
	}
}

func TestLoad_EnvExpandsMapKeys(t *testing.T) {
	t.Setenv("RM_TEST_KEY", "router")
	path := t.TempDir() + "/config.yaml"
	y := "ollama:\n  models:\n    ${RM_TEST_KEY}: m:1b\n"
	if err := os.WriteFile(path, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Ollama.Models["router"] != "m:1b" {
		t.Fatalf("got %v", cfg.Ollama.Models)
	}
}
