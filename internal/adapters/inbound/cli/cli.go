// Package cli implements the querylens-index commands on top of the indexing service.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Quinos2003/querylens/internal/core/ports"
)

const Usage = `usage: querylens-index <command> [args]

commands:
  seed [--dsn URL] [--role NAME] [--force]
                   load the sample dataset and read-only role into an empty database;
                   the role password comes from QUERYLENS_RO_PASSWORD
  migrate          create or verify the querylens schema
  schema           (re)embed tables and columns
  docs [dir]       sync .md and .txt files from dir (default QUERYLENS_DOCS_DIR); files no longer there are removed
  all [dir]        schema, then docs
  stats            counts and the embedding model in use`

type Runner struct {
	Index   ports.IndexService
	DocsDir string
	Out     io.Writer
}

// Run dispatches a command. migrate needs no work here: the composition root migrates on start.
func (r Runner) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(Usage)
	}
	switch args[0] {
	case "migrate":
		fmt.Fprintln(r.Out, "querylens schema is up to date")
		return nil
	case "schema":
		return r.schema(ctx)
	case "docs":
		return r.docs(ctx, r.dir(args))
	case "all":
		if err := r.schema(ctx); err != nil {
			return err
		}
		return r.docs(ctx, r.dir(args))
	case "stats":
		return r.stats(ctx)
	}
	return fmt.Errorf("unknown command %q\n\n%s", args[0], Usage)
}

func (r Runner) dir(args []string) string {
	if len(args) > 1 {
		return args[1]
	}
	return r.DocsDir
}

func (r Runner) schema(ctx context.Context) error {
	rep, err := r.Index.IndexSchema(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Out, "schema: %d entries, %d embedded, %d unchanged, %d removed\n", rep.Total, rep.Embedded, rep.Unchanged, rep.Deleted)
	return nil
}

func (r Runner) docs(ctx context.Context, dir string) error {
	docs, err := ReadDocs(dir)
	if err != nil {
		return err
	}
	if len(docs) == 0 {
		fmt.Fprintf(r.Out, "docs: no .md or .txt files in %s\n", dir)
		return nil
	}
	rep, err := r.Index.SyncDocs(ctx, docs)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Out, "docs: %d files, %d chunks, %d embedded, %d unchanged, %d removed\n", len(docs), rep.Total, rep.Embedded, rep.Unchanged, rep.Deleted)
	return nil
}

func (r Runner) stats(ctx context.Context) error {
	s, err := r.Index.Stats(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Out, "embedding model: %s (%d dims)\ntables: %d\ncolumns: %d\ndoc sources: %d\ndoc chunks: %d\n",
		s.EmbedModel, s.EmbedDim, s.Tables, s.Columns, s.Sources, s.Chunks)
	return nil
}

// ReadDocs loads .md and .txt files under dir, keyed by their path relative to dir.
func ReadDocs(dir string) ([]ports.Document, error) {
	var docs []ports.Document
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".md" && ext != ".txt" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		docs = append(docs, ports.Document{Source: filepath.ToSlash(rel), Content: string(b)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read docs from %s: %w", dir, err)
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].Source < docs[j].Source })
	return docs, nil
}
