package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

// clearEnv blanks every querylens setting so a developer's exported .env cannot leak into tests.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "QUERYLENS_") {
			t.Setenv(k, "")
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)
	t.Setenv("QUERYLENS_META_DSN", "postgres://meta")
	t.Setenv("QUERYLENS_DATA_DSN", "postgres://data")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxRows != 200 || c.EmbedDim != 1536 || c.StatementTimeout != 5*time.Second {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if len(c.AllowedTables) != 1 || c.AllowedTables[0] != "public.*" {
		t.Fatalf("allowed tables = %v", c.AllowedTables)
	}
	if c.LLMProvider != "openai-compat" || c.LLMBaseURL != "http://localhost:11434/v1" || c.LLMModel != "qwen2.5-coder:7b" || c.LLMAPIKey != "" {
		t.Fatalf("llm defaults = %q %q %q", c.LLMProvider, c.LLMBaseURL, c.LLMModel)
	}
}

func TestLLMModelDefaultFollowsProvider(t *testing.T) {
	clearEnv(t)
	t.Setenv("QUERYLENS_META_DSN", "x")
	t.Setenv("QUERYLENS_DATA_DSN", "x")
	t.Setenv("QUERYLENS_LLM_PROVIDER", "anthropic")
	c, err := Load()
	if err != nil || c.LLMModel != "claude-sonnet-5" {
		t.Fatalf("model = %q, err = %v", c.LLMModel, err)
	}
	t.Setenv("QUERYLENS_LLM_MODEL", "gemini-2.0-flash")
	t.Setenv("QUERYLENS_LLM_PROVIDER", "openai-compat")
	if c, err = Load(); err != nil || c.LLMModel != "gemini-2.0-flash" {
		t.Fatalf("explicit model = %q, err = %v", c.LLMModel, err)
	}
}

func TestOpenAICompatNeedsHTTPBaseURL(t *testing.T) {
	clearEnv(t)
	t.Setenv("QUERYLENS_META_DSN", "x")
	t.Setenv("QUERYLENS_DATA_DSN", "x")
	t.Setenv("QUERYLENS_LLM_PROVIDER", "openai-compat")
	for _, bad := range []string{"localhost:11434/v1", "ftp://host/v1", "https://"} {
		t.Setenv("QUERYLENS_LLM_BASE_URL", bad)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "QUERYLENS_LLM_BASE_URL") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	t.Setenv("QUERYLENS_LLM_BASE_URL", "https://generativelanguage.googleapis.com/v1beta/openai")
	if _, err := Load(); err != nil {
		t.Fatalf("valid URL rejected: %v", err)
	}
	t.Setenv("QUERYLENS_LLM_PROVIDER", "none")
	t.Setenv("QUERYLENS_LLM_BASE_URL", "nonsense")
	if _, err := Load(); err != nil {
		t.Fatalf("base URL must only matter for openai-compat: %v", err)
	}
}

func TestEmbedBaseURLAndKey(t *testing.T) {
	clearEnv(t)
	t.Setenv("QUERYLENS_META_DSN", "x")
	t.Setenv("QUERYLENS_DATA_DSN", "x")
	t.Setenv("OPENAI_API_KEY", "sk-fallback")
	c, err := Load()
	if err != nil || c.EmbedBaseURL != "https://api.openai.com/v1" || c.EmbedAPIKey != "sk-fallback" {
		t.Fatalf("defaults: %q %q %v", c.EmbedBaseURL, c.EmbedAPIKey, err)
	}
	t.Setenv("QUERYLENS_EMBED_API_KEY", "gemini-key")
	t.Setenv("QUERYLENS_EMBED_BASE_URL", "https://generativelanguage.googleapis.com/v1beta/openai")
	if c, err = Load(); err != nil || c.EmbedAPIKey != "gemini-key" || !strings.Contains(c.EmbedBaseURL, "generativelanguage") {
		t.Fatalf("override: %q %q %v", c.EmbedBaseURL, c.EmbedAPIKey, err)
	}
	t.Setenv("QUERYLENS_EMBED_BASE_URL", "generativelanguage.googleapis.com")
	if _, err = Load(); err == nil || !strings.Contains(err.Error(), "QUERYLENS_EMBED_BASE_URL") {
		t.Fatalf("bad URL accepted: %v", err)
	}
	t.Setenv("QUERYLENS_EMBED_PROVIDER", "ollama")
	if _, err = Load(); err != nil {
		t.Fatalf("base URL must only matter for the openai provider: %v", err)
	}
}

func TestLoadCollectsAllErrors(t *testing.T) {
	t.Setenv("QUERYLENS_META_DSN", "")
	t.Setenv("QUERYLENS_DATA_DSN", "")
	t.Setenv("QUERYLENS_MAX_ROWS", "-1")
	t.Setenv("QUERYLENS_TRANSPORT", "grpc")
	t.Setenv("QUERYLENS_LLM_PROVIDER", "bard")
	_, err := Load()
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"META_DSN", "DATA_DSN", "MAX_ROWS", "TRANSPORT", "LLM_PROVIDER"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %s", err, want)
		}
	}
}

func TestAllowedTablesNormalised(t *testing.T) {
	t.Setenv("QUERYLENS_META_DSN", "x")
	t.Setenv("QUERYLENS_DATA_DSN", "x")
	t.Setenv("QUERYLENS_ALLOWED_TABLES", " Public.Users , ,sales.* ")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.AllowedTables, "|") != "public.users|sales.*" {
		t.Fatalf("got %v", c.AllowedTables)
	}
}
