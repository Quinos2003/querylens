package config

import (
	"errors"
	"fmt"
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
	MinScore         float64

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
	}
	var errs []error
	var err error
	if c.MaxRows, err = strconv.Atoi(getenv("QUERYLENS_MAX_ROWS", "200")); err != nil || c.MaxRows <= 0 {
		errs = append(errs, fmt.Errorf("QUERYLENS_MAX_ROWS must be a positive integer"))
	}
	if c.MaxCost, err = strconv.ParseFloat(getenv("QUERYLENS_MAX_COST", "100000"), 64); err != nil || c.MaxCost <= 0 {
		errs = append(errs, fmt.Errorf("QUERYLENS_MAX_COST must be a positive number"))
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
	switch c.Transport {
	case "stdio", "http":
	default:
		errs = append(errs, fmt.Errorf("QUERYLENS_TRANSPORT must be stdio or http, got %q", c.Transport))
	}
	return c, errors.Join(errs...)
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
