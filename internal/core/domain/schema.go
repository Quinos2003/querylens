package domain

import (
	"fmt"
	"strings"
)

type Column struct {
	Name         string
	DataType     string
	Nullable     bool
	IsPrimaryKey bool
	Comment      string
	SampleValues []string
}

type ForeignKey struct {
	Column    string
	RefSchema string
	RefTable  string
	RefColumn string
}

type Table struct {
	Schema      string
	Name        string
	Comment     string
	Columns     []Column
	ForeignKeys []ForeignKey
}

func (t Table) QualifiedName() string {
	return t.Schema + "." + t.Name
}

// Describe renders the natural-language text that gets embedded for retrieval.
func (t Table) Describe() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Table %s", t.QualifiedName())
	if t.Comment != "" {
		fmt.Fprintf(&b, ": %s", t.Comment)
	}
	b.WriteString(".\nColumns: ")
	fks := map[string]ForeignKey{}
	for _, fk := range t.ForeignKeys {
		fks[fk.Column] = fk
	}
	for i, c := range t.Columns {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(c.describeInline(fks))
	}
	b.WriteString(".")
	if rel := t.RelatedTables(); len(rel) > 0 {
		fmt.Fprintf(&b, "\nRelated: %s.", strings.Join(rel, ", "))
	}
	return b.String()
}

// DescribeColumn renders the embedded text for a single column.
func (t Table) DescribeColumn(c Column) string {
	fks := map[string]ForeignKey{}
	for _, fk := range t.ForeignKeys {
		fks[fk.Column] = fk
	}
	s := fmt.Sprintf("Column %s.%s %s", t.QualifiedName(), c.Name, c.describeInline(fks))
	if c.Comment != "" {
		s += ": " + c.Comment
	}
	if t.Comment != "" {
		s += ". Belongs to table " + t.Name + ": " + t.Comment
	}
	return s
}

func (c Column) describeInline(fks map[string]ForeignKey) string {
	parts := []string{c.DataType}
	if c.IsPrimaryKey {
		parts = append(parts, "PK")
	}
	if fk, ok := fks[c.Name]; ok {
		parts = append(parts, fmt.Sprintf("FK %s.%s", fk.RefTable, fk.RefColumn))
	}
	if len(c.SampleValues) > 0 {
		parts[0] = c.DataType + ": " + strings.Join(c.SampleValues, " | ")
	}
	return fmt.Sprintf("%s (%s)", c.Name, strings.Join(parts, ", "))
}

func (t Table) RelatedTables() []string {
	seen := map[string]bool{}
	var out []string
	for _, fk := range t.ForeignKeys {
		name := fk.RefSchema + "." + fk.RefTable
		if name == t.QualifiedName() || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, fk.RefTable)
	}
	return out
}

type ScoredTable struct {
	Schema      string
	Name        string
	Description string
	Score       float64
	MatchedVia  []string // column names that pulled this table in, if any
	Expanded    bool     // added through foreign-key expansion rather than similarity
}

func (s ScoredTable) QualifiedName() string { return s.Schema + "." + s.Name }

// SchemaEntry is one embedded unit: a table or a column description.
type SchemaEntry struct {
	Kind        string // "table" | "column"
	Schema      string
	Table       string
	Column      string
	Description string
	ContentHash string
}

type SchemaHit struct {
	Entry SchemaEntry
	Score float64
}

type SchemaEntryKey struct {
	Kind   string
	Schema string
	Table  string
	Column string
}

func (e SchemaEntry) Key() SchemaEntryKey {
	return SchemaEntryKey{Kind: e.Kind, Schema: e.Schema, Table: e.Table, Column: e.Column}
}
