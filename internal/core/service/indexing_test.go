package service

import (
	"context"
	"testing"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

func TestIndexSchemaIsIncrementalAndPrunes(t *testing.T) {
	emb := &fakeEmbedder{vocab: vocab}
	schema := newFakeSchemaIndex()
	intro := &fakeIntrospector{tables: paymentsTables()}
	guard := &fakeGuard{deny: map[string]bool{"public.payroll": true}}
	x := NewIndexer(emb, schema, newFakeDocIndex(), intro, fakeChunker{}, guard)
	ctx := context.Background()

	r, err := x.IndexSchema(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 4 allowed tables (payroll denied, hr not public) with 3+2+1+2 columns.
	if r.Total != 12 || r.Embedded != 12 || r.Unchanged != 0 {
		t.Fatalf("first run = %+v", r)
	}

	r, _ = x.IndexSchema(ctx)
	if r.Embedded != 0 || r.Unchanged != 12 || emb.calls != 1 {
		t.Fatalf("second run should not embed: %+v, calls=%d", r, emb.calls)
	}

	intro.tables[3].Comment = "app users who pay"
	intro.tables = append(intro.tables[:1], intro.tables[2:]...) // drop merchants
	r, _ = x.IndexSchema(ctx)
	if r.Embedded != 3 || r.Deleted != 3 {
		t.Fatalf("after change = %+v (users table+2 cols re-embedded, merchants table+2 cols deleted)", r)
	}
	if _, ok := schema.entries[domain.SchemaEntryKey{Kind: "table", Schema: "public", Table: "merchants"}]; ok {
		t.Fatal("merchants not pruned")
	}
}

func TestIngestDocsIsIncrementalAndTruncatesShrunkDocs(t *testing.T) {
	emb := &fakeEmbedder{vocab: vocab}
	docs := newFakeDocIndex()
	x := NewIndexer(emb, newFakeSchemaIndex(), docs, &fakeIntrospector{}, fakeChunker{}, &fakeGuard{})
	ctx := context.Background()

	r, err := x.IngestDocs(ctx, []ports.Document{{Source: "a.md", Content: "one\n\ntwo\n\nthree"}, {Source: "b.md", Content: "refund"}})
	if err != nil || r.Total != 4 || r.Embedded != 4 {
		t.Fatalf("first = %+v, err %v", r, err)
	}
	r, _ = x.IngestDocs(ctx, []ports.Document{{Source: "a.md", Content: "one\n\nTWO"}})
	if r.Total != 2 || r.Embedded != 1 || r.Unchanged != 1 || r.Deleted != 1 {
		t.Fatalf("second = %+v", r)
	}
	if len(docs.chunks["a.md"]) != 2 || docs.chunks["a.md"][1].Content != "TWO" {
		t.Fatalf("chunks = %+v", docs.chunks["a.md"])
	}
}

func TestStats(t *testing.T) {
	emb := &fakeEmbedder{vocab: vocab}
	x := NewIndexer(emb, newFakeSchemaIndex(), newFakeDocIndex(), &fakeIntrospector{tables: paymentsTables()}, fakeChunker{}, &fakeGuard{})
	ctx := context.Background()
	x.IndexSchema(ctx)
	x.IngestDocs(ctx, []ports.Document{{Source: "a.md", Content: "x\n\ny"}})
	s, err := x.Stats(ctx)
	if err != nil || s.EmbedModel != "fake" || s.EmbedDim != len(vocab) || s.Tables != 5 || s.Sources != 1 || s.Chunks != 2 {
		t.Fatalf("stats = %+v, err %v", s, err)
	}
}

func TestSyncDocsRemovesSourcesNotInTheSet(t *testing.T) {
	docs := newFakeDocIndex()
	x := NewIndexer(&fakeEmbedder{vocab: vocab}, newFakeSchemaIndex(), docs, &fakeIntrospector{}, fakeChunker{}, &fakeGuard{})
	ctx := context.Background()
	x.IngestDocs(ctx, []ports.Document{{Source: "old.md", Content: "a\n\nb"}, {Source: "keep.md", Content: "c"}})
	r, err := x.SyncDocs(ctx, []ports.Document{{Source: "keep.md", Content: "c"}})
	if err != nil || r.Deleted != 2 || r.Unchanged != 1 {
		t.Fatalf("report = %+v, err %v", r, err)
	}
	if _, ok := docs.chunks["old.md"]; ok {
		t.Fatal("old.md not pruned")
	}
}
