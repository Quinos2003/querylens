package postgres

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateRunes(t *testing.T) {
	if got := truncateRunes("short", 10); got != "short" {
		t.Fatalf("got %q", got)
	}
	if got := truncateRunes(strings.Repeat("a", 2500), maxAuditText); len(got) != maxAuditText {
		t.Fatalf("len = %d", len(got))
	}
	got := truncateRunes(strings.Repeat("₹", 2500), maxAuditText)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != maxAuditText {
		t.Fatalf("runes = %d valid = %v", utf8.RuneCountInString(got), utf8.ValidString(got))
	}
}
