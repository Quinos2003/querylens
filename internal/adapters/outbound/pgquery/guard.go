// Package pgquery implements ports.QueryGuard with libpg_query, the real Postgres parser.
package pgquery

import (
	"fmt"
	"sort"
	"strings"

	pg "github.com/pganalyze/pg_query_go/v6"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

type Guard struct {
	allow         []string
	defaultSchema string
}

// NewGuard builds a guard. allowed entries are "schema.table" or "schema.*".
// Unqualified table names resolve to defaultSchema, matching the executor's search_path.
func NewGuard(allowed []string, defaultSchema string) *Guard {
	norm := make([]string, 0, len(allowed))
	for _, a := range allowed {
		if a = strings.TrimSpace(a); a != "" {
			norm = append(norm, a)
		}
	}
	return &Guard{allow: norm, defaultSchema: defaultSchema}
}

func (g *Guard) Validate(sql string, maxRows int) (domain.ValidatedQuery, error) {
	if strings.TrimSpace(sql) == "" {
		return domain.ValidatedQuery{}, domain.Reject(domain.RejectEmpty, "query is empty")
	}
	tree, err := pg.Parse(sql)
	if err != nil {
		return domain.ValidatedQuery{}, domain.Reject(domain.RejectParse, "%v", err)
	}
	switch n := len(tree.Stmts); {
	case n == 0:
		return domain.ValidatedQuery{}, domain.Reject(domain.RejectEmpty, "query contains no statements")
	case n > 1:
		return domain.ValidatedQuery{}, domain.Reject(domain.RejectMultiStatement, "expected exactly one statement, got %d", n)
	}

	sel := tree.Stmts[0].GetStmt().GetSelectStmt()
	if sel == nil {
		return domain.ValidatedQuery{}, domain.Reject(domain.RejectStatementType, "only SELECT is allowed, got %s", stmtKind(tree.Stmts[0].GetStmt()))
	}

	w := &walker{guard: g, tables: map[string]bool{}}
	w.selectStmt(sel, nil)
	if w.err != nil {
		return domain.ValidatedQuery{}, w.err
	}

	var warnings []string
	if maxRows > 0 {
		if warn := enforceLimit(sel, maxRows); warn != "" {
			warnings = append(warnings, warn)
		}
	}

	out, err := pg.Deparse(tree)
	if err != nil {
		return domain.ValidatedQuery{}, fmt.Errorf("deparse: %w", err)
	}
	tables := make([]string, 0, len(w.tables))
	for t := range w.tables {
		tables = append(tables, t)
	}
	sort.Strings(tables)
	return domain.ValidatedQuery{Original: sql, SQL: out, Tables: tables, Warnings: warnings}, nil
}

func (g *Guard) AllowsTable(qualified string) bool {
	return g.allowed(qualified)
}

func (g *Guard) allowed(qualified string) bool {
	for _, a := range g.allow {
		if a == qualified {
			return true
		}
		if schema, ok := strings.CutSuffix(a, ".*"); ok && strings.HasPrefix(qualified, schema+".") {
			return true
		}
	}
	return false
}

func stmtKind(n *pg.Node) string {
	if n == nil || n.GetNode() == nil {
		return "unknown"
	}
	m := n.ProtoReflect()
	if fd := m.WhichOneof(m.Descriptor().Oneofs().ByName("node")); fd != nil {
		return string(fd.Message().Name())
	}
	return "unknown"
}

type walker struct {
	guard  *Guard
	tables map[string]bool
	err    error
}

func (w *walker) fail(code domain.RejectCode, format string, args ...any) {
	if w.err == nil {
		w.err = domain.Reject(code, format, args...)
	}
}

// selectStmt walks a SELECT with CTE scoping: names from WITH shadow tables only inside this statement,
// and a non-recursive CTE body sees only the CTEs declared before it.
func (w *walker) selectStmt(s *pg.SelectStmt, scope map[string]bool) {
	if s == nil || w.err != nil {
		return
	}
	if s.IntoClause != nil {
		w.fail(domain.RejectStatementType, "SELECT INTO creates a table and is not allowed")
		return
	}
	if len(s.LockingClause) > 0 {
		w.fail(domain.RejectLocking, "FOR UPDATE/SHARE locking clauses are not allowed")
		return
	}

	inner := scope
	if wc := s.WithClause; wc != nil {
		inner = copyScope(scope)
		names := make([]string, 0, len(wc.Ctes))
		for _, c := range wc.Ctes {
			names = append(names, c.GetCommonTableExpr().GetCtename())
		}
		for i, c := range wc.Ctes {
			cte := c.GetCommonTableExpr()
			bodyScope := copyScope(scope)
			visible := names[:i]
			if wc.Recursive {
				visible = names
			}
			for _, n := range visible {
				bodyScope[n] = true
			}
			w.node(cte.GetCtequery(), bodyScope)
		}
		for _, n := range names {
			inner[n] = true
		}
	}

	w.message(s.ProtoReflect(), inner, map[protoreflect.Name]bool{"with_clause": true})
}

func (w *walker) node(n *pg.Node, scope map[string]bool) {
	if n == nil || w.err != nil {
		return
	}
	switch v := n.GetNode().(type) {
	case *pg.Node_SelectStmt:
		w.selectStmt(v.SelectStmt, scope)
		return
	case *pg.Node_InsertStmt, *pg.Node_UpdateStmt, *pg.Node_DeleteStmt, *pg.Node_MergeStmt:
		w.fail(domain.RejectModifyingCTE, "data-modifying statement (%s) inside query is not allowed", stmtKind(n))
		return
	case *pg.Node_RangeVar:
		w.rangeVar(v.RangeVar, scope)
		return
	case *pg.Node_FuncCall:
		w.funcCall(v.FuncCall)
	case *pg.Node_LockingClause:
		w.fail(domain.RejectLocking, "FOR UPDATE/SHARE locking clauses are not allowed")
		return
	case *pg.Node_IntoClause:
		w.fail(domain.RejectStatementType, "SELECT INTO creates a table and is not allowed")
		return
	}
	w.message(n.ProtoReflect(), scope, nil)
}

// message recurses into every populated field, dispatching Node and SelectStmt values back to node/selectStmt.
func (w *walker) message(m protoreflect.Message, scope map[string]bool, skip map[protoreflect.Name]bool) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if w.err != nil {
			return false
		}
		if skip[fd.Name()] || fd.Kind() != protoreflect.MessageKind {
			return true
		}
		if fd.IsList() {
			l := v.List()
			for i := 0; i < l.Len(); i++ {
				w.value(l.Get(i).Message(), scope)
			}
			return true
		}
		if fd.IsMap() {
			return true
		}
		w.value(v.Message(), scope)
		return true
	})
}

func (w *walker) value(m protoreflect.Message, scope map[string]bool) {
	switch v := m.Interface().(type) {
	case *pg.Node:
		w.node(v, scope)
	case *pg.SelectStmt:
		w.selectStmt(v, scope)
	case *pg.RangeVar:
		w.rangeVar(v, scope)
	case *pg.IntoClause:
		w.fail(domain.RejectStatementType, "SELECT INTO creates a table and is not allowed")
	default:
		w.message(m, scope, nil)
	}
}

func (w *walker) rangeVar(rv *pg.RangeVar, scope map[string]bool) {
	if rv == nil {
		return
	}
	if rv.Catalogname != "" {
		w.fail(domain.RejectTable, "cross-database reference %s.%s.%s is not allowed", rv.Catalogname, rv.Schemaname, rv.Relname)
		return
	}
	schema := rv.Schemaname
	if schema == "" {
		if scope[rv.Relname] {
			return
		}
		schema = w.guard.defaultSchema
		// pg_catalog is searched before any search_path entry, so an unqualified pg_* name is a catalog relation.
		if strings.HasPrefix(rv.Relname, "pg_") {
			schema = "pg_catalog"
		}
	}
	q := schema + "." + rv.Relname
	if !w.guard.allowed(q) {
		w.fail(domain.RejectTable, "table %s is not in the allowlist", q)
		return
	}
	w.tables[q] = true
	if rv.Alias != nil {
		w.message(rv.Alias.ProtoReflect(), scope, nil)
	}
}

func (w *walker) funcCall(fc *pg.FuncCall) {
	if len(fc.Funcname) == 0 {
		return
	}
	name := strings.ToLower(fc.Funcname[len(fc.Funcname)-1].GetString_().GetSval())
	if blockedFunction(name) {
		w.fail(domain.RejectFunction, "function %s is not allowed", name)
	}
}

func copyScope(s map[string]bool) map[string]bool {
	out := make(map[string]bool, len(s))
	for k, v := range s {
		out[k] = v
	}
	return out
}
