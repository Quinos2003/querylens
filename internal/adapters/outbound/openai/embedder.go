// Package openai implements ports.Embedder against the OpenAI embeddings API.
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const defaultBaseURL = "https://api.openai.com/v1"

// maxBatch stays at 100 because Gemini's OpenAI-compatible endpoint rejects larger embedding batches.
const maxBatch = 100

type Embedder struct {
	apiKey    string
	model     string
	dim       int
	baseURL   string
	batchSize int
	http      *http.Client
}

type Option func(*Embedder)

func WithBaseURL(u string) Option { return func(e *Embedder) { e.baseURL = strings.TrimRight(u, "/") } }

func New(apiKey, model string, dim int, opts ...Option) (*Embedder, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("openai: an API key is required (QUERYLENS_EMBED_API_KEY or OPENAI_API_KEY)")
	}
	e := &Embedder{apiKey: apiKey, model: model, dim: dim, baseURL: defaultBaseURL, batchSize: maxBatch, http: &http.Client{Timeout: 60 * time.Second}}
	for _, o := range opts {
		o(e)
	}
	return e, nil
}

func (e *Embedder) Model() string { return e.model }
func (e *Embedder) Dim() int      { return e.dim }

func (e *Embedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += e.batchSize {
		end := min(start+e.batchSize, len(texts))
		vecs, err := e.embedBatch(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, vecs...)
	}
	return out, nil
}

type request struct {
	Model      string   `json:"model"`
	Input      []string `json:"input"`
	Dimensions int      `json:"dimensions,omitempty"`
}

type response struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (e *Embedder) embedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	body, err := json.Marshal(request{Model: e.model, Input: texts, Dimensions: e.dim})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+e.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openai embeddings: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return nil, err
	}
	var r response
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("openai embeddings: status %d: decode: %w", resp.StatusCode, err)
	}
	if resp.StatusCode != http.StatusOK {
		msg := http.StatusText(resp.StatusCode)
		if r.Error != nil {
			msg = r.Error.Message
		}
		return nil, fmt.Errorf("openai embeddings: status %d: %s", resp.StatusCode, msg)
	}
	if len(r.Data) != len(texts) {
		return nil, fmt.Errorf("openai embeddings: got %d vectors for %d inputs", len(r.Data), len(texts))
	}
	sort.Slice(r.Data, func(i, j int) bool { return r.Data[i].Index < r.Data[j].Index })
	out := make([][]float32, len(r.Data))
	for i, d := range r.Data {
		if len(d.Embedding) != e.dim {
			return nil, fmt.Errorf("openai embeddings: model returned dimension %d, configured %d", len(d.Embedding), e.dim)
		}
		out[i] = d.Embedding
	}
	return out, nil
}
