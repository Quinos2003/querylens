package pgquery

import (
	"fmt"

	pg "github.com/pganalyze/pg_query_go/v6"
)

// enforceLimit makes the top-level SELECT return at most maxRows, returning a warning when it rewrote the query.
func enforceLimit(s *pg.SelectStmt, maxRows int) string {
	max := int64(maxRows)
	switch {
	case s.LimitCount == nil:
		s.LimitCount = pg.MakeAConstIntNode(max, -1)
		s.LimitOption = pg.LimitOption_LIMIT_OPTION_COUNT
		return fmt.Sprintf("added LIMIT %d", max)
	case s.LimitOption == pg.LimitOption_LIMIT_OPTION_WITH_TIES:
		s.LimitCount = pg.MakeAConstIntNode(min(constLimit(s.LimitCount, max), max), -1)
		s.LimitOption = pg.LimitOption_LIMIT_OPTION_COUNT
		return "removed WITH TIES so the row cap is exact"
	}
	if n, ok := intConst(s.LimitCount); ok && n >= 0 && n <= max {
		return ""
	}
	s.LimitCount = pg.MakeAConstIntNode(max, -1)
	s.LimitOption = pg.LimitOption_LIMIT_OPTION_COUNT
	return fmt.Sprintf("clamped LIMIT to %d", max)
}

func intConst(n *pg.Node) (int64, bool) {
	c := n.GetAConst()
	if c == nil || c.Isnull || c.GetIval() == nil {
		return 0, false
	}
	return int64(c.GetIval().Ival), true
}

func constLimit(n *pg.Node, def int64) int64 {
	if v, ok := intConst(n); ok && v >= 0 {
		return v
	}
	return def
}
