package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

func request() ports.GenerateRequest {
	return ports.GenerateRequest{
		Question: "failed payments by merchant last week",
		Tables: []domain.Table{{
			Schema: "public", Name: "transactions", Comment: "UPI payments",
			Columns: []domain.Column{
				{Name: "id", DataType: "uuid", IsPrimaryKey: true},
				{Name: "merchant_id", DataType: "bigint", Nullable: true},
				{Name: "amount_paise", DataType: "bigint", Comment: "amount in paise"},
				{Name: "status", DataType: "text", SampleValues: []string{"FAILED", "SUCCESS"}},
			},
			ForeignKeys: []domain.ForeignKey{{Column: "merchant_id", RefSchema: "public", RefTable: "merchants", RefColumn: "id"}},
		}},
		Docs:     []domain.ScoredChunk{{Chunk: domain.DocChunk{Source: "docs/dict.md", Content: "Failure rate excludes PENDING."}}},
		Feedback: "table public.payroll is not in the allowlist",
	}
}

func TestBuildPrompt(t *testing.T) {
	p := BuildPrompt(request())
	for _, want := range []string{
		"TABLE public.transactions -- UPI payments",
		"  id uuid NOT NULL PRIMARY KEY\n",
		"  merchant_id bigint REFERENCES public.merchants(id)\n",
		"  amount_paise bigint NOT NULL -- amount in paise\n",
		"  status text NOT NULL -- values: FAILED, SUCCESS\n",
		`<note source="docs/dict.md">`,
		"<question>\nfailed payments by merchant last week\n</question>",
		"<validator_feedback>\ntable public.payroll is not in the allowlist",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q\n%s", want, p)
		}
	}
	if strings.Contains(BuildPrompt(ports.GenerateRequest{Question: "q"}), "validator_feedback") {
		t.Error("feedback block rendered without feedback")
	}
}

func fakeClaude(t *testing.T, status int, body string, seen *map[string]any) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("X-Api-Key") != "k" {
			t.Errorf("unexpected request %s key=%q", r.URL.Path, r.Header.Get("X-Api-Key"))
		}
		raw, _ := io.ReadAll(r.Body)
		if seen != nil {
			json.Unmarshal(raw, seen)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
}

func message(stop, text string) string {
	b, _ := json.Marshal(map[string]any{
		"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-5",
		"content":     []map[string]any{{"type": "text", "text": text}},
		"stop_reason": stop, "usage": map[string]any{"input_tokens": 10, "output_tokens": 5},
	})
	return string(b)
}

func newGen(t *testing.T, url string) *Generator {
	g, err := New("k", "claude-sonnet-5", option.WithBaseURL(url), option.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGenerateParsesStructuredOutput(t *testing.T) {
	var seen map[string]any
	out := `{"sql":"SELECT 1","explanation":"trivial","tables":["public.transactions"]}`
	s := fakeClaude(t, 200, message("end_turn", out), &seen)
	defer s.Close()

	got, err := newGen(t, s.URL).Generate(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if got.SQL != "SELECT 1" || got.Explanation != "trivial" || got.Tables[0] != "public.transactions" || got.Question == "" {
		t.Fatalf("got %+v", got)
	}
	if seen["model"] != "claude-sonnet-5" {
		t.Fatalf("model = %v", seen["model"])
	}
	format := seen["output_config"].(map[string]any)["format"].(map[string]any)
	if format["type"] != "json_schema" || format["schema"].(map[string]any)["additionalProperties"] != false {
		t.Fatalf("output_config = %v", seen["output_config"])
	}
	msgs := seen["messages"].([]any)
	if !strings.Contains(string(mustJSON(msgs)), "TABLE public.transactions") {
		t.Fatal("schema not sent in the user message")
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func TestGenerateErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"refusal", 200, `{"id":"m","type":"message","role":"assistant","model":"x","content":[],"stop_reason":"refusal","stop_details":{"type":"refusal","category":null,"explanation":"policy"},"usage":{"input_tokens":1,"output_tokens":0}}`, "declined"},
		{"truncated", 200, message("max_tokens", `{"sql":"SEL`), "truncated"},
		{"bad json", 200, message("end_turn", "not json"), "decode structured output"},
		{"empty sql", 200, message("end_turn", `{"sql":" ","explanation":"cannot answer","tables":[]}`), "no SQL: cannot answer"},
		{"api error", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, "status 429"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := fakeClaude(t, tc.status, tc.body, nil)
			defer s.Close()
			_, err := newGen(t, s.URL).Generate(context.Background(), request())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestNewRequiresKey(t *testing.T) {
	if _, err := New("", "m"); err == nil {
		t.Fatal("expected error")
	}
}
