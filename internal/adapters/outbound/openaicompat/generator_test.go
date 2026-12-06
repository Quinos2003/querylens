package openaicompat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

const answer = `{"sql":"SELECT count(*) FROM public.transactions","explanation":"counts rows","tables":["public.transactions"]}`

func completion(content, finish string) string {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
		"finish_reason": finish,
		"message":       map[string]any{"role": "assistant", "content": content},
	}}})
	return string(b)
}

type recorder struct {
	mu     sync.Mutex
	bodies []map[string]any
	auth   []string
}

func (r *recorder) server(t *testing.T, handle func(n int, body map[string]any) (int, string)) *httptest.Server {
	return r.serverCtx(t, func(_ context.Context, n int, body map[string]any) (int, string) { return handle(n, body) })
}

func (r *recorder) serverCtx(t *testing.T, handle func(ctx context.Context, n int, body map[string]any) (int, string)) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/chat/completions" || req.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
		}
		raw, _ := io.ReadAll(req.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		r.mu.Lock()
		r.bodies = append(r.bodies, body)
		r.auth = append(r.auth, req.Header.Get("Authorization"))
		n := len(r.bodies)
		r.mu.Unlock()
		status, resp := handle(req.Context(), n, body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(s.Close)
	return s
}

func gen(t *testing.T, url, key string, opts ...Option) *Generator {
	t.Helper()
	g, err := New(url+"/v1/", "qwen2.5-coder:7b", key, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func req() ports.GenerateRequest {
	return ports.GenerateRequest{
		Question: "how many transactions",
		Tables:   []domain.Table{{Schema: "public", Name: "transactions", Columns: []domain.Column{{Name: "id", DataType: "uuid"}}}},
	}
}

func TestGenerateSuccess(t *testing.T) {
	rec := &recorder{}
	s := rec.server(t, func(int, map[string]any) (int, string) { return 200, completion(answer, "stop") })
	out, err := gen(t, s.URL, "secret").Generate(context.Background(), req())
	if err != nil {
		t.Fatal(err)
	}
	if out.SQL != "SELECT count(*) FROM public.transactions" || out.Question != "how many transactions" || len(out.Tables) != 1 {
		t.Fatalf("out = %+v", out)
	}
	body := rec.bodies[0]
	if body["model"] != "qwen2.5-coder:7b" || body["temperature"] != float64(0) {
		t.Errorf("body = %v", body)
	}
	if rf := body["response_format"].(map[string]any); rf["type"] != "json_schema" {
		t.Errorf("response_format = %v", rf)
	}
	msgs := body["messages"].([]any)
	if sys := msgs[0].(map[string]any)["content"].(string); !strings.Contains(sys, "single read-only SQL query") || !strings.Contains(sys, "only a JSON object") {
		t.Errorf("system prompt = %q", sys)
	}
	if user := msgs[1].(map[string]any)["content"].(string); !strings.Contains(user, "TABLE public.transactions") {
		t.Errorf("user prompt = %q", user)
	}
	if rec.auth[0] != "Bearer secret" {
		t.Errorf("auth = %q", rec.auth[0])
	}
}

func TestGenerateWithoutKeySendsNoAuthorization(t *testing.T) {
	rec := &recorder{}
	s := rec.server(t, func(int, map[string]any) (int, string) { return 200, completion(answer, "stop") })
	if _, err := gen(t, s.URL, "").Generate(context.Background(), req()); err != nil {
		t.Fatal(err)
	}
	if rec.auth[0] != "" {
		t.Errorf("auth = %q, want none", rec.auth[0])
	}
}

func TestGenerateToleratesWrappedJSON(t *testing.T) {
	for name, content := range map[string]string{
		"fenced": "```json\n" + answer + "\n```",
		"prose":  "Sure, here you go:\n" + answer + "\nLet me know if you need more.",
	} {
		t.Run(name, func(t *testing.T) {
			s := (&recorder{}).server(t, func(int, map[string]any) (int, string) { return 200, completion(content, "stop") })
			out, err := gen(t, s.URL, "").Generate(context.Background(), req())
			if err != nil || !strings.HasPrefix(out.SQL, "SELECT count(*)") {
				t.Fatalf("out = %+v, err = %v", out, err)
			}
		})
	}
}

func TestGenerateMalformedIsStructured(t *testing.T) {
	s := (&recorder{}).server(t, func(int, map[string]any) (int, string) { return 200, completion("SELECT 1", "stop") })
	_, err := gen(t, s.URL, "").Generate(context.Background(), req())
	if _, ok := domain.AsMalformedOutput(err); !ok {
		t.Fatalf("err = %v, want MalformedOutputError", err)
	}
}

func TestGenerateFallsBackToJSONObject(t *testing.T) {
	rec := &recorder{}
	s := rec.server(t, func(_ int, body map[string]any) (int, string) {
		if body["response_format"].(map[string]any)["type"] == "json_schema" {
			return 400, `{"error":{"message":"response_format json_schema not supported"}}`
		}
		return 200, completion(answer, "stop")
	})
	g := gen(t, s.URL, "")
	for i := 0; i < 2; i++ {
		if _, err := g.Generate(context.Background(), req()); err != nil {
			t.Fatal(err)
		}
	}
	var types []string
	for _, b := range rec.bodies {
		types = append(types, b["response_format"].(map[string]any)["type"].(string))
	}
	if strings.Join(types, ",") != "json_schema,json_object,json_object" {
		t.Fatalf("formats = %v, want schema tried once then json_object", types)
	}
}

func TestGenerateErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"unauthorized", 401, `{"error":{"message":"invalid api key"}}`, "status 401: invalid api key"},
		{"rate limited", 429, `{"error":{"message":"slow down"}}`, "status 429: slow down"},
		{"server error", 503, `upstream down`, "status 503: Service Unavailable"},
		{"truncated", 200, completion(`{"sql":"SEL`, "length"), "truncated"},
		{"no choices", 200, `{"choices":[]}`, "no choices"},
		{"not json", 200, `<html>`, "decode response"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := (&recorder{}).server(t, func(int, map[string]any) (int, string) { return tc.status, tc.body })
			_, err := gen(t, s.URL, "secret").Generate(context.Background(), req())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatalf("error leaks the API key: %v", err)
			}
		})
	}
}

// slowServer never answers; handlers exit when the client gives up so Close does not block.
func slowServer(t *testing.T) *httptest.Server {
	return (&recorder{}).serverCtx(t, func(ctx context.Context, _ int, _ map[string]any) (int, string) {
		<-ctx.Done()
		return 200, ""
	})
}

func TestGenerateTimeout(t *testing.T) {
	s := slowServer(t)
	start := time.Now()
	_, err := gen(t, s.URL, "", WithTimeout(100*time.Millisecond)).Generate(context.Background(), req())
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("err = %v after %v, want timeout", err, time.Since(start))
	}
}

func TestGenerateHonoursContextCancel(t *testing.T) {
	s := slowServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := gen(t, s.URL, "").Generate(ctx, req()); err == nil || !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatalf("err = %v", err)
	}
}

func TestNewValidates(t *testing.T) {
	if _, err := New("", "m", ""); err == nil {
		t.Error("empty base URL accepted")
	}
	if _, err := New("http://x", "", ""); err == nil {
		t.Error("empty model accepted")
	}
}
