// Package openaicompat implements ports.SQLGenerator against any OpenAI-compatible chat
// completions API: Ollama, Gemini, Groq, OpenRouter, OpenAI itself.
package openaicompat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Quinos2003/querylens/internal/adapters/outbound/sqlprompt"
	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

// jsonOnly is appended to the shared system prompt because many open models ignore
// response_format unless the instruction is also in the prompt.
const jsonOnly = "\n\nRespond with only a JSON object with the keys sql, explanation and tables. No prose, no code fences."

type Generator struct {
	baseURL string
	model   string
	apiKey  string
	http    *http.Client
	// schemaUnsupported is set once the server rejects json_schema, so later calls go straight to json_object.
	schemaUnsupported atomic.Bool
}

var _ ports.SQLGenerator = (*Generator)(nil)

type Option func(*Generator)

func WithTimeout(d time.Duration) Option { return func(g *Generator) { g.http.Timeout = d } }

// New builds a generator. apiKey may be empty for servers that need none, such as local Ollama.
func New(baseURL, model, apiKey string, opts ...Option) (*Generator, error) {
	if baseURL == "" {
		return nil, fmt.Errorf("openaicompat: base URL is required")
	}
	if model == "" {
		return nil, fmt.Errorf("openaicompat: model is required")
	}
	g := &Generator{
		baseURL: strings.TrimRight(baseURL, "/"),
		model:   model,
		apiKey:  apiKey,
		// Local models on CPU can take minutes on the first call while the weights load.
		http: &http.Client{Timeout: 3 * time.Minute},
	}
	for _, o := range opts {
		o(g)
	}
	return g, nil
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model          string    `json:"model"`
	Messages       []message `json:"messages"`
	Temperature    float64   `json:"temperature"`
	ResponseFormat any       `json:"response_format,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content string `json:"content"`
			Refusal string `json:"refusal"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// statusError keeps the HTTP status so the json_schema fallback can recognise a 400.
type statusError struct {
	status int
	msg    string
}

func (e *statusError) Error() string { return fmt.Sprintf("llm: status %d: %s", e.status, e.msg) }

func (g *Generator) Generate(ctx context.Context, req ports.GenerateRequest) (domain.GeneratedSQL, error) {
	msgs := []message{
		{Role: "system", Content: sqlprompt.System + jsonOnly},
		{Role: "user", Content: sqlprompt.Build(req)},
	}
	var content string
	var err error
	if !g.schemaUnsupported.Load() {
		content, err = g.complete(ctx, msgs, map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "sql_answer",
				"strict": true,
				"schema": sqlprompt.OutputSchema,
			},
		})
		var se *statusError
		if errors.As(err, &se) && se.status == http.StatusBadRequest {
			g.schemaUnsupported.Store(true)
		}
	}
	if g.schemaUnsupported.Load() && (err != nil || content == "") {
		content, err = g.complete(ctx, msgs, map[string]any{"type": "json_object"})
	}
	if err != nil {
		return domain.GeneratedSQL{}, err
	}
	out, err := sqlprompt.Decode(content)
	if err != nil {
		return domain.GeneratedSQL{}, err
	}
	return domain.GeneratedSQL{Question: req.Question, SQL: out.SQL, Explanation: out.Explanation, Tables: out.Tables}, nil
}

func (g *Generator) complete(ctx context.Context, msgs []message, format any) (string, error) {
	body, err := json.Marshal(chatRequest{Model: g.model, Messages: msgs, Temperature: 0, ResponseFormat: format})
	if err != nil {
		return "", err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if g.apiKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+g.apiKey)
	}
	resp, err := g.http.Do(hreq)
	if err != nil {
		return "", fmt.Errorf("llm request to %s: %w", g.baseURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", fmt.Errorf("llm: read response: %w", err)
	}
	var r chatResponse
	decodeErr := json.Unmarshal(raw, &r)
	if resp.StatusCode != http.StatusOK {
		msg := http.StatusText(resp.StatusCode)
		if decodeErr == nil && r.Error != nil && r.Error.Message != "" {
			msg = r.Error.Message
		}
		return "", &statusError{status: resp.StatusCode, msg: msg}
	}
	if decodeErr != nil {
		return "", fmt.Errorf("llm: decode response: %w", decodeErr)
	}
	if len(r.Choices) == 0 {
		return "", fmt.Errorf("llm: response has no choices")
	}
	c := r.Choices[0]
	if c.Message.Refusal != "" {
		return "", fmt.Errorf("llm declined the request: %s", c.Message.Refusal)
	}
	if c.FinishReason == "length" {
		return "", fmt.Errorf("llm: output truncated at the model's token limit")
	}
	return c.Message.Content, nil
}
