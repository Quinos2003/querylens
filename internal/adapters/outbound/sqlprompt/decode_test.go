package sqlprompt

import (
	"testing"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

func TestDecodeAccepts(t *testing.T) {
	cases := map[string]string{
		"plain":            `{"sql":"SELECT 1","explanation":"e","tables":["public.t"]}`,
		"fenced":           "```json\n{\"sql\":\"SELECT 1\",\"explanation\":\"e\",\"tables\":[\"public.t\"]}\n```",
		"prose":            "Here is the query:\n{\"sql\":\"SELECT 1\",\"explanation\":\"e\",\"tables\":[\"public.t\"]}\nHope it helps.",
		"other json first": `{"note":"x"} {"sql":"SELECT 1","explanation":"e","tables":["public.t"]}`,
		"brace prose":      "Use {curly} care. {\"sql\":\"SELECT 1\",\"explanation\":\"e\",\"tables\":[\"public.t\"]}",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := Decode(in)
			if err != nil || out.SQL != "SELECT 1" || out.Explanation != "e" || len(out.Tables) != 1 {
				t.Fatalf("Decode = %+v, %v", out, err)
			}
		})
	}
}

func TestDecodeRejectsAsMalformed(t *testing.T) {
	for name, in := range map[string]string{
		"empty":     "   ",
		"no json":   "SELECT * FROM t",
		"truncated": `{"sql":"SELECT 1","expla`,
		"empty sql": `{"sql":"  ","explanation":"cannot answer","tables":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Decode(in)
			if _, ok := domain.AsMalformedOutput(err); !ok {
				t.Fatalf("err = %v, want MalformedOutputError", err)
			}
		})
	}
}
