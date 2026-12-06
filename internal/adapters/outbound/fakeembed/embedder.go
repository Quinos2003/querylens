// Package fakeembed is a deterministic, offline Embedder based on feature hashing of words.
// Similarity reflects shared vocabulary, which is enough to exercise retrieval without an API key.
package fakeembed

import (
	"context"
	"hash/fnv"
	"math"
	"strings"
	"unicode"
)

type Embedder struct {
	dim int
}

func New(dim int) *Embedder { return &Embedder{dim: dim} }

func (e *Embedder) Model() string { return "fake-hash" }
func (e *Embedder) Dim() int      { return e.dim }

func (e *Embedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = e.vector(t)
	}
	return out, nil
}

func (e *Embedder) vector(text string) []float32 {
	v := make([]float32, e.dim)
	for _, w := range tokens(text) {
		h := fnv.New64a()
		h.Write([]byte(w))
		sum := h.Sum64()
		sign := float32(1)
		if sum&1 == 1 {
			sign = -1
		}
		v[(sum>>1)%uint64(e.dim)] += sign
	}
	var norm float64
	for _, x := range v {
		norm += float64(x * x)
	}
	if norm == 0 {
		v[0] = 1
		return v
	}
	n := float32(math.Sqrt(norm))
	for i := range v {
		v[i] /= n
	}
	return v
}

func tokens(s string) []string {
	fields := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := fields[:0]
	for _, f := range fields {
		if len(f) < 2 || stop[f] {
			continue
		}
		if len(f) > 3 && strings.HasSuffix(f, "s") && !strings.HasSuffix(f, "ss") {
			f = f[:len(f)-1]
		}
		out = append(out, f)
	}
	return out
}

var stop = map[string]bool{"the": true, "of": true, "and": true, "to": true, "in": true, "is": true, "a": true, "an": true, "by": true, "for": true, "on": true, "or": true, "which": true, "what": true, "with": true, "per": true}
