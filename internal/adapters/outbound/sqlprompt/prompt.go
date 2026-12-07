// Package sqlprompt holds the text-to-SQL prompt shared by every SQLGenerator adapter.
package sqlprompt

import (
	"fmt"
	"strings"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

// System instructs the model how to write SQL for querylens.
const System = `You translate questions about a PostgreSQL database into a single read-only SQL query.

Rules:
- Write exactly one PostgreSQL SELECT statement (CTEs allowed). Never write INSERT, UPDATE, DELETE, DDL, SET, COPY, or locking clauses.
- Use only the tables and columns in the provided schema. Qualify tables with their schema. If the schema cannot answer the question, say so in the explanation and return the closest useful query.
- Prefer aggregates and filters that keep the result small; do not select every column of a large table.
- Read column comments carefully: they carry units, enum values and meaning. Amounts stored in paise must be divided by 100 when the question asks for rupees.
- Use the reference notes for business definitions when they apply.
- In tables, list every schema-qualified table the query reads.`

// OutputSchema is the JSON shape every generator asks the model to return.
var OutputSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"sql":         map[string]any{"type": "string", "description": "A single PostgreSQL SELECT statement"},
		"explanation": map[string]any{"type": "string", "description": "One or two sentences on how the query answers the question and any assumptions made"},
		"tables":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	},
	"required":             []string{"sql", "explanation", "tables"},
	"additionalProperties": false,
}

// Build renders the per-request context: relevant schemas, reference notes, the question,
// and the guard's feedback on a previous attempt if there was one.
func Build(req ports.GenerateRequest) string {
	var b strings.Builder
	b.WriteString("<schema>\n")
	for _, t := range req.Tables {
		writeTable(&b, t)
	}
	b.WriteString("</schema>\n")
	if len(req.Docs) > 0 {
		b.WriteString("\n<reference_notes>\n")
		for _, d := range req.Docs {
			fmt.Fprintf(&b, "<note source=%q>\n%s\n</note>\n", d.Chunk.Source, d.Chunk.Content)
		}
		b.WriteString("</reference_notes>\n")
	}
	fmt.Fprintf(&b, "\n<question>\n%s\n</question>\n", req.Question)
	if req.Feedback != "" {
		fmt.Fprintf(&b, "\n<validator_feedback>\n%s\n</validator_feedback>\n", req.Feedback)
	}
	return b.String()
}

func writeTable(b *strings.Builder, t domain.Table) {
	fmt.Fprintf(b, "TABLE %s", t.QualifiedName())
	if t.Comment != "" {
		fmt.Fprintf(b, " -- %s", t.Comment)
	}
	b.WriteString("\n")
	fks := map[string]domain.ForeignKey{}
	for _, fk := range t.ForeignKeys {
		fks[fk.Column] = fk
	}
	for _, c := range t.Columns {
		fmt.Fprintf(b, "  %s %s", c.Name, c.DataType)
		if !c.Nullable {
			b.WriteString(" NOT NULL")
		}
		if c.IsPrimaryKey {
			b.WriteString(" PRIMARY KEY")
		}
		if fk, ok := fks[c.Name]; ok {
			fmt.Fprintf(b, " REFERENCES %s.%s(%s)", fk.RefSchema, fk.RefTable, fk.RefColumn)
		}
		var notes []string
		if c.Comment != "" {
			notes = append(notes, c.Comment)
		}
		if len(c.SampleValues) > 0 {
			notes = append(notes, "values: "+strings.Join(c.SampleValues, ", "))
		}
		if len(notes) > 0 {
			fmt.Fprintf(b, " -- %s", strings.Join(notes, "; "))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
}
