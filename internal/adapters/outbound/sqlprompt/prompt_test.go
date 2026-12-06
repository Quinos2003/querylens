package sqlprompt

import (
	"strings"
	"testing"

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

func TestBuild(t *testing.T) {
	p := Build(request())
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
	if strings.Contains(Build(ports.GenerateRequest{Question: "q"}), "validator_feedback") {
		t.Error("feedback block rendered without feedback")
	}
}
