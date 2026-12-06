package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Quinos2003/querylens/internal/core/ports"
)

type fakeIndex struct {
	docs   []ports.Document
	schema int
}

func (f *fakeIndex) IndexSchema(context.Context) (ports.IndexReport, error) {
	f.schema++
	return ports.IndexReport{Total: 10, Embedded: 4, Unchanged: 6, Deleted: 1}, nil
}

func (f *fakeIndex) IngestDocs(_ context.Context, d []ports.Document) (ports.IndexReport, error) {
	f.docs = d
	return ports.IndexReport{Total: 5, Embedded: 5}, nil
}

func (f *fakeIndex) SyncDocs(ctx context.Context, d []ports.Document) (ports.IndexReport, error) {
	return f.IngestDocs(ctx, d)
}

func (f *fakeIndex) Stats(context.Context) (ports.Stats, error) {
	return ports.Stats{EmbedModel: "m", EmbedDim: 3, Tables: 7}, nil
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadDocs(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "b.md"), "# B")
	writeFile(t, filepath.Join(dir, "sub", "a.TXT"), "a")
	writeFile(t, filepath.Join(dir, "image.png"), "x")
	writeFile(t, filepath.Join(dir, ".git", "notes.md"), "hidden")
	docs, err := ReadDocs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].Source != "b.md" || docs[1].Source != "sub/a.TXT" {
		t.Fatalf("docs = %+v", docs)
	}
	if _, err := ReadDocs(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("expected error for missing dir")
	}
}

func TestCommands(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "x.md"), "hello")
	idx := &fakeIndex{}
	var out bytes.Buffer
	r := Runner{Index: idx, DocsDir: dir, Out: &out}
	ctx := context.Background()

	if err := r.Run(ctx, []string{"all"}); err != nil {
		t.Fatal(err)
	}
	if idx.schema != 1 || len(idx.docs) != 1 || !strings.Contains(out.String(), "schema: 10 entries, 4 embedded") || !strings.Contains(out.String(), "docs: 1 files, 5 chunks") {
		t.Fatalf("out = %s", out.String())
	}
	out.Reset()
	if err := r.Run(ctx, []string{"docs", t.TempDir()}); err != nil || !strings.Contains(out.String(), "no .md or .txt files") {
		t.Fatalf("err = %v, out = %s", err, out.String())
	}
	out.Reset()
	if err := r.Run(ctx, []string{"stats"}); err != nil || !strings.Contains(out.String(), "embedding model: m (3 dims)\ntables: 7") {
		t.Fatalf("out = %s", out.String())
	}
	if err := r.Run(ctx, []string{"nope"}); err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Fatalf("err = %v", err)
	}
	if err := r.Run(ctx, nil); err == nil {
		t.Fatal("expected usage error")
	}
}
