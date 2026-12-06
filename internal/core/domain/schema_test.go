package domain

import (
	"strings"
	"testing"
)

func sampleTable() Table {
	return Table{
		Schema:  "public",
		Name:    "transactions",
		Comment: "UPI payment transactions",
		Columns: []Column{
			{Name: "id", DataType: "uuid", IsPrimaryKey: true},
			{Name: "merchant_id", DataType: "uuid"},
			{Name: "status", DataType: "text", SampleValues: []string{"SUCCESS", "FAILED"}},
		},
		ForeignKeys: []ForeignKey{
			{Column: "merchant_id", RefSchema: "public", RefTable: "merchants", RefColumn: "id"},
			{Column: "merchant_id", RefSchema: "public", RefTable: "merchants", RefColumn: "id"},
		},
	}
}

func TestDescribe(t *testing.T) {
	got := sampleTable().Describe()
	for _, want := range []string{
		"Table public.transactions: UPI payment transactions.",
		"id (uuid, PK)",
		"merchant_id (uuid, FK merchants.id)",
		"status (text: SUCCESS | FAILED)",
		"Related: merchants.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("description missing %q:\n%s", want, got)
		}
	}
}

func TestRelatedTablesDedupesAndSkipsSelf(t *testing.T) {
	tb := sampleTable()
	tb.ForeignKeys = append(tb.ForeignKeys, ForeignKey{Column: "parent_id", RefSchema: "public", RefTable: "transactions", RefColumn: "id"})
	if got := tb.RelatedTables(); len(got) != 1 || got[0] != "merchants" {
		t.Fatalf("got %v", got)
	}
}

func TestDescribeColumnIncludesTableContext(t *testing.T) {
	tb := sampleTable()
	got := tb.DescribeColumn(tb.Columns[2])
	if !strings.HasPrefix(got, "Column public.transactions.status") || !strings.Contains(got, "UPI payment transactions") {
		t.Fatalf("got %q", got)
	}
}
