package config

import (
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/flipslidersand-labs/reasoning-mesh/internal/knowledge"
	"github.com/flipslidersand-labs/reasoning-mesh/internal/validate"
)

// maxConfigSize limits config file reads to 1 MiB to prevent OOM from oversized files.
const maxConfigSize = 1 << 20 // 1 MiB

// envVarRe matches ${VAR} and ${VAR:-default} placeholders.
var envVarRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)

// expandEnvString replaces ${VAR} occurrences in a single decoded string value
// with the corresponding OS environment variable. ${VAR:-default} falls back to
// default when VAR is unset (use ${VAR:-} to allow an empty value). Names of
// unset variables that have no default are appended to *missing (never their
// values) and the placeholder is left as is. Expansion runs on already-parsed
// YAML values, so characters such as "#", "!", "~", quotes and backslashes in
// a variable's value cannot change how the YAML is parsed.
func expandEnvString(s string, missing *[]string) string {
	return envVarRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := envVarRe.FindStringSubmatch(m)
		if v, ok := os.LookupEnv(sub[1]); ok {
			return v
		}
		if sub[2] != "" {
			return sub[3]
		}
		for _, n := range *missing {
			if n == sub[1] {
				return m
			}
		}
		*missing = append(*missing, sub[1])
		return m
	})
}

// expandEnvValue walks v and expands ${VAR} in every string field, including
// strings nested in structs, pointers, slices and map values. Map keys are not
// expanded.
func expandEnvValue(v reflect.Value, missing *[]string) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(expandEnvString(v.String(), missing))
		}
	case reflect.Ptr, reflect.Interface:
		if !v.IsNil() {
			expandEnvValue(v.Elem(), missing)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			expandEnvValue(v.Field(i), missing)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			expandEnvValue(v.Index(i), missing)
		}
	case reflect.Map:
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		for _, k := range keys {
			elem := reflect.New(v.Type().Elem()).Elem()
			elem.Set(v.MapIndex(k))
			expandEnvValue(elem, missing)
			v.SetMapIndex(k, elem)
		}
	}
}

type Config struct {
	Ollama   OllamaConfig           `yaml:"ollama"`
	Qdrant   QdrantConfig           `yaml:"qdrant"`
	Embedder EmbedderConfig         `yaml:"embedder"`
	Server   ServerConfig           `yaml:"server"`
	Scorer   knowledge.ScorerConfig `yaml:"scorer"`
}

type OllamaConfig struct {
	Endpoint       string            `yaml:"endpoint"`
	TimeoutSeconds int               `yaml:"timeout_seconds"`
	Models         map[string]string `yaml:"models"`
	// NumPredict caps generated tokens per /api/generate call.
	// 0 = client default (ollama.DefaultNumPredict).
	NumPredict int `yaml:"num_predict"`
}

type QdrantConfig struct {
	Endpoint string `yaml:"endpoint"`
	// APIKey is sent as the api-key header when set (use ${QDRANT_API_KEY}).
	// Empty = unauthenticated Qdrant.
	APIKey      string            `yaml:"api_key"`
	Collections map[string]string `yaml:"collections"`
	// UpsertBatchSize controls how many points are sent per BulkUpsert call
	// in Extractor.Run. Default 0 means the extractor uses its built-in default (32).
	UpsertBatchSize int `yaml:"upsert_batch_size"`
	// TimeoutSeconds is the HTTP client timeout for Qdrant requests.
	// Default 0 means the client uses its built-in default (30s).
	TimeoutSeconds int `yaml:"timeout_seconds"`
}

type EmbedderConfig struct {
	Endpoint   string `yaml:"endpoint"`
	APIKey     string `yaml:"api_key"`
	Collection string `yaml:"collection"`
	BatchSize  int    `yaml:"batch_size"`
	Dim        int    `yaml:"dim"`
}

type ServerConfig struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
}

// MaxTimeoutSeconds is the upper bound (24h) for *.timeout_seconds settings.
// It keeps time.Duration(x)*time.Second from overflowing into a negative value.
const MaxTimeoutSeconds = 86400

// Validate returns an error listing all missing or invalid required fields.
func (c *Config) Validate() error {
	var errs []string
	if c.Ollama.Endpoint == "" {
		errs = append(errs, "ollama.endpoint required")
	}
	if c.Ollama.TimeoutSeconds <= 0 {
		errs = append(errs, "ollama.timeout_seconds must be > 0")
	} else if c.Ollama.TimeoutSeconds > MaxTimeoutSeconds {
		errs = append(errs, fmt.Sprintf("ollama.timeout_seconds must be <= %d", MaxTimeoutSeconds))
	}
	if c.Qdrant.TimeoutSeconds > MaxTimeoutSeconds {
		errs = append(errs, fmt.Sprintf("qdrant.timeout_seconds must be <= %d", MaxTimeoutSeconds))
	}
	if c.Qdrant.Endpoint == "" {
		errs = append(errs, "qdrant.endpoint required")
	}
	if c.Embedder.Endpoint == "" {
		errs = append(errs, "embedder.endpoint required")
	}
	if c.Server.Port == 0 {
		errs = append(errs, "server.port required")
	}
	if c.Ollama.Models["router"] == "" {
		errs = append(errs, "ollama.models.router required")
	}
	if c.Ollama.Models["knowledge"] == "" {
		errs = append(errs, "ollama.models.knowledge required")
	}
	if c.Embedder.Dim <= 0 {
		errs = append(errs, "embedder.dim must be > 0")
	}
	if c.Qdrant.Collections["knowledge"] == "" {
		errs = append(errs, "qdrant.collections.knowledge required")
	}
	// Validate each collection name to prevent path traversal via config.
	for key, name := range c.Qdrant.Collections {
		if err := validate.CollectionName(name); err != nil {
			errs = append(errs, fmt.Sprintf("qdrant.collections.%s: %v", key, err))
		}
	}
	if c.Embedder.Collection != "" {
		if err := validate.CollectionName(c.Embedder.Collection); err != nil {
			errs = append(errs, fmt.Sprintf("embedder.collection: %v", err))
		}
	}
	if c.Scorer.Alpha <= 0 {
		errs = append(errs, "scorer.alpha must be > 0")
	}
	if c.Scorer.Beta <= 0 {
		errs = append(errs, "scorer.beta must be > 0")
	}
	if c.Scorer.FreshnessLambda < 0 {
		errs = append(errs, "scorer.freshness_lambda must be >= 0")
	}
	if c.Scorer.TaskBoost <= 0 {
		errs = append(errs, "scorer.task_boost must be > 0")
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid config: %s", strings.Join(errs, "; "))
	}
	return nil
}

// Load reads the YAML config at path, applies ${ENV_VAR} expansion, enforces a
// 1 MiB size limit, and returns a Config. Errors always include the path so
// callers can identify which file caused the problem.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxConfigSize+1))
	if err != nil {
		return nil, fmt.Errorf("config %s: read: %w", path, err)
	}
	if int64(len(data)) > maxConfigSize {
		return nil, fmt.Errorf("config %s: file exceeds maximum allowed size of %d bytes", path, maxConfigSize)
	}

	// Defaults first so an omitted or partial scorer: keeps the rest (#274).
	cfg := Config{Scorer: knowledge.DefaultScorerConfig()}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("config %s: parse: %w", path, err)
	}

	// Expand ${ENV_VAR} placeholders in string fields after parsing, so values
	// containing YAML-special characters survive intact.
	var missing []string
	expandEnvValue(reflect.ValueOf(&cfg), &missing)
	if len(missing) > 0 {
		return nil, fmt.Errorf("config %s: unset env var(s): %s", path, strings.Join(missing, ", "))
	}
	return &cfg, nil
}
