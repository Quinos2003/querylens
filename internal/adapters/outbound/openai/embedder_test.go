package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func server(t *testing.T, dim int, calls *int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		if r.Header.Get("Authorization") != "Bearer k" || r.URL.Path != "/embeddings" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"message":"bad key"}}`))
			return
		}
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		var data []item
		// Return in reverse order to prove the adapter sorts by index.
		for i := len(req.Input) - 1; i >= 0; i-- {
			v := make([]float32, dim)
			v[0] = float32(len(req.Input[i]))
			data = append(data, item{Index: i, Embedding: v})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
}

func TestEmbedBatchesAndOrders(t *testing.T) {
	calls := 0
	s := server(t, 3, &calls)
	defer s.Close()
	e, _ := New("k", "m", 3, WithBaseURL(s.URL))
	e.batchSize = 2
	got, err := e.Embed(context.Background(), []string{"a", "bb", "ccc", "dddd", "eeeee"})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
	for i, v := range got {
		if v[0] != float32(i+1) {
			t.Fatalf("vector %d out of order: %v", i, v)
		}
	}
}

func TestEmbedErrors(t *testing.T) {
	calls := 0
	s := server(t, 5, &calls)
	defer s.Close()

	e, _ := New("k", "m", 3, WithBaseURL(s.URL))
	if _, err := e.Embed(context.Background(), []string{"x"}); err == nil || !strings.Contains(err.Error(), "dimension 5") {
		t.Fatalf("expected dimension error, got %v", err)
	}
	bad, _ := New("wrong", "m", 5, WithBaseURL(s.URL))
	if _, err := bad.Embed(context.Background(), []string{"x"}); err == nil || !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("expected API error, got %v", err)
	}
	if _, err := New("", "m", 5); err == nil {
		t.Fatal("expected missing key error")
	}
}

func TestBaseURLTrailingSlash(t *testing.T) {
	var path string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,2,3]}]}`))
	}))
	defer s.Close()
	e, _ := New("k", "m", 3, WithBaseURL(s.URL+"/v1beta/openai/"))
	if _, err := e.Embed(context.Background(), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if path != "/v1beta/openai/embeddings" {
		t.Fatalf("path = %q", path)
	}
}
