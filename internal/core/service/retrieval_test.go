package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)


type retrievalFixture struct {
	r      *Retrieval
	emb    *fakeEmbedder
	schema *fakeSchemaIndex
	docs   *fakeDocIndex
}

func newRetrievalFixture(t *testing.T) retrievalFixture {
	t.Helper()
	emb := &fakeEmbedder{vocab: vocab}
	schema := newFakeSchemaIndex()
	docs := newFakeDocIndex()
	intro := &fakeIntrospector{tables: paymentsTables()}
	guard := &fakeGuard{deny: map[string]bool{"public.payroll": true}}
	idx := NewIndexer(emb, schema, docs, intro, fakeChunker{}, guard)
	if _, err := idx.IndexSchema(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := NewRetrieval(RetrievalConfig{MinScore: 0.2}, emb, schema, docs, intro, guard)
	return retrievalFixture{r: r, emb: emb, schema: schema, docs: docs}
}

func names(ts []domain.ScoredTable) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.Name)
	}
	return out
}

func TestSearchTablesRanksAndExpandsForeignKeys(t *testing.T) {
	f := newRetrievalFixture(t)
	got, err := f.r.SearchTables(context.Background(), "payment failure", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0].Name != "transactions" || got[0].Expanded {
		t.Fatalf("top table = %v", names(got))
	}
	exp := map[string]bool{}
	for _, st := range got[1:] {
		if !st.Expanded {
			t.Fatalf("only one ranked table requested, got %v", names(got))
		}
		exp[st.Name] = true
	}
	if !exp["merchants"] || !exp["failure_codes"] {
		t.Fatalf("expected FK expansion to merchants and failure_codes, got %v", names(got))
	}
}

func TestSearchTablesRollsUpColumnHits(t *testing.T) {
	f := newRetrievalFixture(t)
	got, err := f.r.SearchTables(context.Background(), "kyc", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "users" || len(got[0].MatchedVia) != 1 || got[0].MatchedVia[0] != "kyc_tier" {
		t.Fatalf("got %+v", got)
	}
}

func TestSearchTablesHidesDisallowedAndBelowThreshold(t *testing.T) {
	f := newRetrievalFixture(t)
	got, err := f.r.SearchTables(context.Background(), "salar", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("payroll and hr.salaries are not allowed, got %v", names(got))
	}
	got, _ = f.r.SearchTables(context.Background(), "zzz nothing matches", 5)
	if len(got) != 0 {
		t.Fatalf("expected nothing above threshold, got %v", names(got))
	}
}

func TestSearchTablesValidatesInput(t *testing.T) {
	f := newRetrievalFixture(t)
	if _, err := f.r.SearchTables(context.Background(), "  ", 5); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("err = %v", err)
	}
	f.emb.err = errors.New("boom")
	if _, err := f.r.SearchTables(context.Background(), "payment", 5); err == nil {
		t.Fatal("expected embed error")
	}
}

func TestGetSchema(t *testing.T) {
	f := newRetrievalFixture(t)
	got, err := f.r.GetSchema(context.Background(), []string{"transactions", "public.merchants", "transactions"})
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d tables, err %v", len(got), err)
	}
	got, err = f.r.GetSchema(context.Background(), []string{"users", "payroll", "nope"})
	if !errors.Is(err, domain.ErrNotFound) || len(got) != 1 {
		t.Fatalf("got %d, err %v", len(got), err)
	}
	if _, err := f.r.GetSchema(context.Background(), nil); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("err = %v", err)
	}
}

func TestSearchDocsFiltersByScore(t *testing.T) {
	f := newRetrievalFixture(t)
	idx := NewIndexer(f.emb, f.schema, f.docs, &fakeIntrospector{}, fakeChunker{}, &fakeGuard{})
	if _, err := idx.IngestDocs(context.Background(), []ports.Document{{Source: "r.md", Content: "refund rules\n\nkyc limits"}}); err != nil {
		t.Fatal(err)
	}
	got, err := f.r.SearchDocs(context.Background(), "refund", 5)
	if err != nil || len(got) != 1 || got[0].Chunk.Content != "refund rules" {
		t.Fatalf("got %+v, err %v", got, err)
	}
}
