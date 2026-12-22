package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	MetaDSN          string
	DataDSN          string
	AllowedTables    []string
	MaxRows          int
	MaxCost          float64
	StatementTimeout time.Duration
	// AuditRetention is how long query_audit rows are kept by the server; 0 keeps them forever.
	AuditRetention time.Duration
	// AuditMaxRows keeps only the newest rows of query_audit; 0 means no row cap.
	AuditMaxRows int
	MinScore     float64

	EmbedProvider string
	EmbedModel    string
	EmbedDim      int
	// EmbedBaseURL and EmbedAPIKey point the openai provider at any OpenAI-compatible embeddings API (e.g. Gemini).
	EmbedBaseURL string
	EmbedAPIKey  string
	OllamaHost   string

	// LLMProvider picks the SQL generator: openai-compat (any OpenAI-style chat API), anthropic, or none.
	LLMProvider  string
	LLMBaseURL   string
	LLMAPIKey    string
	LLMModel     string
	AnthropicKey string

	DocsDir   string
	Transport string
	HTTPAddr  string

	// APIKeys are bearer keys for the HTTP transport; without them it only binds to loopback.
	APIKeys []string
	// TrustProxy honours forwarding headers for rate limiting; enable only behind a proxy you control.
	TrustProxy bool
	// ClientIPHeader, when set with TrustProxy, is a header the edge overwrites (e.g. CF-Connecting-IP).
	ClientIPHeader string
	// TrustedHops is how many proxies append to X-Forwarded-For; the client is that many entries from the right.
	TrustedHops      int
	RateLimitPerMin  int
	RateLimitBurst   int
	GenerateDailyCap int
	// Playground serves the anonymous public web page at / on the HTTP transport; off unless enabled.
	Playground bool
}

func Load() (Config, error) {
	c := Config{
		MetaDSN:       os.Getenv("QUERYLENS_META_DSN"),
		DataDSN:       os.Getenv("QUERYLENS_DATA_DSN"),
		AllowedTables: splitList(getenv("QUERYLENS_ALLOWED_TABLES", "public.*")),
		EmbedProvider: getenv("QUERYLENS_EMBED_PROVIDER", "openai"),
		EmbedModel:    getenv("QUERYLENS_EMBED_MODEL", "text-embedding-3-small"),
		EmbedBaseURL:  getenv("QUERYLENS_EMBED_BASE_URL", "https://api.openai.com/v1"),
		EmbedAPIKey:   getenv("QUERYLENS_EMBED_API_KEY", os.Getenv("OPENAI_API_KEY")),
		OllamaHost:    getenv("OLLAMA_HOST", "http://localhost:11434"),
		LLMProvider:   getenv("QUERYLENS_LLM_PROVIDER", "openai-compat"),
		LLMBaseURL:    getenv("QUERYLENS_LLM_BASE_URL", "http://localhost:11434/v1"),
		LLMAPIKey:     os.Getenv("QUERYLENS_LLM_API_KEY"),
		AnthropicKey:  os.Getenv("ANTHROPIC_API_KEY"),
		DocsDir:       getenv("QUERYLENS_DOCS_DIR", "./docs"),
		Transport:     getenv("QUERYLENS_TRANSPORT", "stdio"),
		HTTPAddr:      getenv("QUERYLENS_HTTP_ADDR", "127.0.0.1:8080"),
		APIKeys:       splitKeys(os.Getenv("QUERYLENS_API_KEYS")),
	}
	var errs []error
	var err error
	if c.MaxRows, err = strconv.Atoi(getenv("QUERYLENS_MAX_ROWS", "200")); err != nil || c.MaxRows <= 0 {
		errs = append(errs, fmt.Errorf("QUERYLENS_MAX_ROWS must be a positive integer"))
	}
	if c.MaxCost, err = strconv.ParseFloat(getenv("QUERYLENS_MAX_COST", "100000"), 64); err != nil || c.MaxCost <= 0 {
		errs = append(errs, fmt.Errorf("QUERYLENS_MAX_COST must be a positive number"))
	}
	if c.AuditRetention, err = time.ParseDuration(getenv("QUERYLENS_AUDIT_RETENTION", "168h")); err != nil || c.AuditRetention < 0 {
		errs = append(errs, fmt.Errorf("QUERYLENS_AUDIT_RETENTION must be a duration such as 168h, or 0 to keep audit rows forever"))
	}
	if c.AuditMaxRows, err = strconv.Atoi(getenv("QUERYLENS_AUDIT_MAX_ROWS", "20000")); err != nil || c.AuditMaxRows < 0 {
		errs = append(errs, fmt.Errorf("QUERYLENS_AUDIT_MAX_ROWS must be 0 (no cap) or a positive integer"))
	}
	if c.StatementTimeout, err = time.ParseDuration(getenv("QUERYLENS_STATEMENT_TIMEOUT", "5s")); err != nil || c.StatementTimeout <= 0 {
		errs = append(errs, fmt.Errorf("QUERYLENS_STATEMENT_TIMEOUT must be a positive duration"))
	}
	if c.MinScore, err = strconv.ParseFloat(getenv("QUERYLENS_MIN_SCORE", "0.25"), 64); err != nil {
		errs = append(errs, fmt.Errorf("QUERYLENS_MIN_SCORE must be a number"))
	}
	if c.EmbedDim, err = strconv.Atoi(getenv("QUERYLENS_EMBED_DIM", "1536")); err != nil || c.EmbedDim <= 0 || c.EmbedDim > 16000 {
		errs = append(errs, fmt.Errorf("QUERYLENS_EMBED_DIM must be between 1 and 16000"))
	}
	if c.MetaDSN == "" {
		errs = append(errs, errors.New("QUERYLENS_META_DSN is required"))
	}
	if c.DataDSN == "" {
		errs = append(errs, errors.New("QUERYLENS_DATA_DSN is required"))
	}
	switch c.EmbedProvider {
	case "openai":
		if !isHTTPURL(c.EmbedBaseURL) {
			errs = append(errs, fmt.Errorf("QUERYLENS_EMBED_BASE_URL must be an http(s) URL such as https://api.openai.com/v1 when QUERYLENS_EMBED_PROVIDER=openai, got %q", c.EmbedBaseURL))
		}
	case "ollama", "fake":
	default:
		errs = append(errs, fmt.Errorf("QUERYLENS_EMBED_PROVIDER must be openai, ollama or fake, got %q", c.EmbedProvider))
	}
	switch c.LLMProvider {
	case "openai-compat":
		c.LLMModel = getenv("QUERYLENS_LLM_MODEL", "qwen2.5-coder:7b")
		if !isHTTPURL(c.LLMBaseURL) {
			errs = append(errs, fmt.Errorf("QUERYLENS_LLM_BASE_URL must be an http(s) URL such as http://localhost:11434/v1 when QUERYLENS_LLM_PROVIDER=openai-compat, got %q", c.LLMBaseURL))
		}
	case "anthropic":
		c.LLMModel = getenv("QUERYLENS_LLM_MODEL", "claude-sonnet-5")
	case "none":
	default:
		errs = append(errs, fmt.Errorf("QUERYLENS_LLM_PROVIDER must be openai-compat, anthropic or none, got %q", c.LLMProvider))
	}
	if c.TrustProxy, err = strconv.ParseBool(getenv("QUERYLENS_TRUST_PROXY", "false")); err != nil {
		errs = append(errs, fmt.Errorf("QUERYLENS_TRUST_PROXY must be true or false"))
	}
	c.ClientIPHeader = strings.TrimSpace(getenv("QUERYLENS_CLIENT_IP_HEADER", ""))
	if c.TrustedHops, err = strconv.Atoi(getenv("QUERYLENS_TRUSTED_HOPS", "1")); err != nil || c.TrustedHops < 1 {
		errs = append(errs, fmt.Errorf("QUERYLENS_TRUSTED_HOPS must be a positive integer"))
	}
	if c.RateLimitPerMin, err = strconv.Atoi(getenv("QUERYLENS_RATE_LIMIT_PER_MIN", "30")); err != nil || c.RateLimitPerMin <= 0 {
		errs = append(errs, fmt.Errorf("QUERYLENS_RATE_LIMIT_PER_MIN must be a positive integer"))
	}
	if c.RateLimitBurst, err = strconv.Atoi(getenv("QUERYLENS_RATE_LIMIT_BURST", "10")); err != nil || c.RateLimitBurst <= 0 {
		errs = append(errs, fmt.Errorf("QUERYLENS_RATE_LIMIT_BURST must be a positive integer"))
	}
	if c.GenerateDailyCap, err = strconv.Atoi(getenv("QUERYLENS_GENERATE_DAILY_CAP", "200")); err != nil || c.GenerateDailyCap < 0 {
		errs = append(errs, fmt.Errorf("QUERYLENS_GENERATE_DAILY_CAP must be 0 (unlimited) or a positive integer"))
	}
	if c.Playground, err = strconv.ParseBool(getenv("QUERYLENS_PLAYGROUND", "false")); err != nil {
		errs = append(errs, fmt.Errorf("QUERYLENS_PLAYGROUND must be true or false"))
	}
	for _, k := range c.APIKeys {
		if len(k) < 20 {
			errs = append(errs, errors.New("each QUERYLENS_API_KEYS entry must be at least 20 characters"))
			break
		}
	}
	switch c.Transport {
	case "stdio":
	case "http":
		if len(c.APIKeys) == 0 && !isLoopback(c.HTTPAddr) {
			errs = append(errs, fmt.Errorf("QUERYLENS_HTTP_ADDR %q is not loopback: set QUERYLENS_API_KEYS before exposing the HTTP transport", c.HTTPAddr))
		}
	default:
		errs = append(errs, fmt.Errorf("QUERYLENS_TRANSPORT must be stdio or http, got %q", c.Transport))
	}
	return c, errors.Join(errs...)
}

// isLoopback is false for empty hosts such as ":8080", which listen on every interface.
func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func splitKeys(s string) []string {
	var out []string
	for _, k := range strings.Split(s, ",") {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	return out
}

func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func getenv(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, strings.ToLower(p))
		}
	}
	return out
}
