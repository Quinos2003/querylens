package core_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/Quinos2003/querylens/"

// The core may import only the standard library and other core packages. Adapters depend on the core,
// never the other way round, so pgx, pg_query, the Anthropic SDK and the MCP SDK stay outside.
func TestCoreImportsOnlyStdlibAndCore(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if isStdlib(p) || strings.HasPrefix(p, module+"internal/core/") {
				continue
			}
			t.Errorf("%s imports %s; core must depend only on the stdlib and core packages", path, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func isStdlib(p string) bool {
	first, _, _ := strings.Cut(p, "/")
	return !strings.Contains(first, ".")
}
