package ollama

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbed(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if req.Model == "missing" {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":"model \"missing\" not found"}`))
			return
		}
		out := make([][]float32, len(req.Input))
		for i, in := range req.Input {
			out[i] = []float32{float32(len(in)), 0}
		}
		json.NewEncoder(w).Encode(map[string]any{"embeddings": out})
	}))
	defer s.Close()

	e := New(s.URL+"/", "nomic", 2)
	e.batchSize = 2
	got, err := e.Embed(context.Background(), []string{"a", "bb", "ccc"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[2][0] != 3 {
		t.Fatalf("got %v", got)
	}
	if _, err := New(s.URL, "nomic", 768).Embed(context.Background(), []string{"x"}); err == nil || !strings.Contains(err.Error(), "dimension 2") {
		t.Fatalf("expected dimension error, got %v", err)
	}
	if _, err := New(s.URL, "missing", 2).Embed(context.Background(), []string{"x"}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected model error, got %v", err)
	}
}
