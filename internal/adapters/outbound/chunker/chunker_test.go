package chunker

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func newChunker(t *testing.T, max, overlap int) *Chunker {
	t.Helper()
	c, err := New(max, overlap)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEmptyAndWhitespace(t *testing.T) {
	c := newChunker(t, 50, 10)
	for _, in := range []string{"", "   \n\n\t", "#  ", "# Only a heading\n\n## Another\n"} {
		got, err := c.Chunk("a.md", in)
		if err != nil || len(got) != 0 {
			t.Fatalf("%q -> %d chunks, err %v", in, len(got), err)
		}
	}
}

func TestSplitsOnHeadingsAndKeepsSmallSectionsWhole(t *testing.T) {
	doc := "intro line\n\n# Refunds\nRefunds are partial or full.\n\n## Mandates\nAutoPay debits retry up to 4 times.\n"
	got, _ := newChunker(t, 200, 20).Chunk("d.md", doc)
	if len(got) != 3 {
		t.Fatalf("want 3 chunks, got %d: %+v", len(got), got)
	}
	if got[0].Heading != "" || got[1].Heading != "Refunds" || got[2].Heading != "Mandates" {
		t.Fatalf("headings = %q %q %q", got[0].Heading, got[1].Heading, got[2].Heading)
	}
	if !strings.HasPrefix(got[1].Content, "# Refunds") {
		t.Fatalf("section should keep its heading line: %q", got[1].Content)
	}
	for i, ch := range got {
		if ch.Index != i || ch.Source != "d.md" || ch.TokenCount == 0 {
			t.Fatalf("bad chunk %d: %+v", i, ch)
		}
	}
}

func TestHeadingInsideCodeFenceIsNotASection(t *testing.T) {
	doc := "# Setup\n```bash\n# install deps\nmake up\n```\nDone.\n"
	got, _ := newChunker(t, 200, 0).Chunk("d.md", doc)
	if len(got) != 1 || !strings.Contains(got[0].Content, "# install deps") {
		t.Fatalf("got %+v", got)
	}
}

func TestHashtagWithoutSpaceIsNotHeading(t *testing.T) {
	got, _ := newChunker(t, 200, 0).Chunk("d.md", "#hashtag text\nmore")
	if len(got) != 1 || got[0].Heading != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestLongSectionRespectsLimitAndOverlaps(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Failure codes\n\n")
	for i := 0; i < 40; i++ {
		b.WriteString("Paragraph ")
		b.WriteString(strings.Repeat("token ", 15))
		b.WriteString("end.\n\n")
	}
	c := newChunker(t, 80, 15)
	got, _ := c.Chunk("d.md", b.String())
	if len(got) < 5 {
		t.Fatalf("expected many chunks, got %d", len(got))
	}
	for i, ch := range got {
		if ch.TokenCount > 80 {
			t.Fatalf("chunk %d has %d tokens > 80", i, ch.TokenCount)
		}
		if ch.Heading != "Failure codes" {
			t.Fatalf("chunk %d lost heading: %q", i, ch.Heading)
		}
		if i > 0 {
			if !strings.HasPrefix(ch.Content, "Failure codes\n\n") {
				t.Fatalf("continuation chunk %d does not repeat heading: %q", i, ch.Content[:40])
			}
			prevTail := c.tail(got[i-1].Content, 15)
			if !strings.Contains(ch.Content, prevTail) {
				t.Fatalf("chunk %d missing overlap %q", i, prevTail)
			}
		}
	}
}

func TestHugeParagraphIsWindowed(t *testing.T) {
	huge := strings.Repeat("ऋण भुगतान failed ", 400)
	c := newChunker(t, 64, 8)
	got, _ := c.Chunk("d.txt", huge)
	if len(got) < 10 {
		t.Fatalf("expected windowing, got %d chunks", len(got))
	}
	for i, ch := range got {
		if ch.TokenCount > 64 {
			t.Fatalf("chunk %d has %d tokens", i, ch.TokenCount)
		}
		if !utf8.ValidString(ch.Content) {
			t.Fatalf("chunk %d is not valid UTF-8", i)
		}
	}
}

func TestInvalidConfig(t *testing.T) {
	for _, tc := range [][2]int{{0, 0}, {10, 10}, {10, -1}} {
		if _, err := New(tc[0], tc[1]); err == nil {
			t.Fatalf("New(%d, %d) should fail", tc[0], tc[1])
		}
	}
}
