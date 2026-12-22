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
	if c.MaxRows != 200 || c.EmbedDim != 1536 || c.StatementTimeout != 5*time.Second || c.AuditRetention != 7*24*time.Hour || c.AuditMaxRows != 20000 {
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

func TestHTTPSecuritySettings(t *testing.T) {
	clearEnv(t)
	t.Setenv("QUERYLENS_META_DSN", "x")
	t.Setenv("QUERYLENS_DATA_DSN", "x")
	c, err := Load()
	if err != nil || c.TrustProxy || c.ClientIPHeader != "" || c.TrustedHops != 1 || c.RateLimitPerMin != 30 || c.RateLimitBurst != 10 || c.GenerateDailyCap != 200 || len(c.APIKeys) != 0 {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	t.Setenv("QUERYLENS_API_KEYS", " Key-One-0123456789abcdef ,, key-two-0123456789abcdef ")
	t.Setenv("QUERYLENS_TRUST_PROXY", "true")
	t.Setenv("QUERYLENS_GENERATE_DAILY_CAP", "0")
	if c.Playground {
		t.Fatal("playground must be opt-in")
	}
	t.Setenv("QUERYLENS_PLAYGROUND", "true")
	t.Setenv("QUERYLENS_CLIENT_IP_HEADER", " CF-Connecting-IP ")
	t.Setenv("QUERYLENS_TRUSTED_HOPS", "3")
	if c, err = Load(); err != nil || len(c.APIKeys) != 2 || !c.Playground || c.APIKeys[0] != "Key-One-0123456789abcdef" || !c.TrustProxy || c.GenerateDailyCap != 0 || c.ClientIPHeader != "CF-Connecting-IP" || c.TrustedHops != 3 {
		t.Fatalf("explicit: keys=%q %+v %v", c.APIKeys, c, err)
	}
	t.Setenv("QUERYLENS_TRUSTED_HOPS", "0")
	if _, err = Load(); err == nil || !strings.Contains(err.Error(), "QUERYLENS_TRUSTED_HOPS") {
		t.Fatalf("zero hops accepted: %v", err)
	}
	t.Setenv("QUERYLENS_TRUSTED_HOPS", "1")
	t.Setenv("QUERYLENS_API_KEYS", "short")
	if _, err = Load(); err == nil || !strings.Contains(err.Error(), "QUERYLENS_API_KEYS") {
		t.Fatalf("short key accepted: %v", err)
	}
}

func TestHTTPRefusesPublicBindWithoutKeys(t *testing.T) {
	clearEnv(t)
	t.Setenv("QUERYLENS_META_DSN", "x")
	t.Setenv("QUERYLENS_DATA_DSN", "x")
	t.Setenv("QUERYLENS_TRANSPORT", "http")
	for addr, ok := range map[string]bool{
		"127.0.0.1:8080": true, "localhost:8080": true, "[::1]:8080": true,
		"0.0.0.0:8080": false, ":8080": false, "10.1.2.3:8080": false, "[::]:8080": false, "bad": false,
	} {
		t.Setenv("QUERYLENS_HTTP_ADDR", addr)
		_, err := Load()
		if ok != (err == nil) {
			t.Errorf("%s: err = %v", addr, err)
		}
	}
	t.Setenv("QUERYLENS_HTTP_ADDR", "0.0.0.0:8080")
	t.Setenv("QUERYLENS_API_KEYS", "key-one-0123456789abcdef")
	if _, err := Load(); err != nil {
		t.Fatalf("public bind with keys refused: %v", err)
	}
}

func TestAuditRetention(t *testing.T) {
	clearEnv(t)
	t.Setenv("QUERYLENS_META_DSN", "x")
	t.Setenv("QUERYLENS_DATA_DSN", "x")
	t.Setenv("QUERYLENS_AUDIT_RETENTION", "0")
	if c, err := Load(); err != nil || c.AuditRetention != 0 {
		t.Fatalf("zero retention: %v %v", c.AuditRetention, err)
	}
	t.Setenv("QUERYLENS_AUDIT_MAX_ROWS", "0")
	if c, err := Load(); err != nil || c.AuditMaxRows != 0 {
		t.Fatalf("zero row cap: %v %v", c.AuditMaxRows, err)
	}
	t.Setenv("QUERYLENS_AUDIT_MAX_ROWS", "-5")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "QUERYLENS_AUDIT_MAX_ROWS") {
		t.Fatalf("negative row cap accepted: %v", err)
	}
	t.Setenv("QUERYLENS_AUDIT_MAX_ROWS", "")
	for _, bad := range []string{"-1h", "week"} {
		t.Setenv("QUERYLENS_AUDIT_RETENTION", bad)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "QUERYLENS_AUDIT_RETENTION") {
			t.Fatalf("%q accepted: %v", bad, err)
		}
	}
}
