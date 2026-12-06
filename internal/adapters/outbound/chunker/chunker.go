// Package chunker implements ports.Chunker: Markdown-aware, token-bounded chunks with overlap.
package chunker

import (
	"fmt"
	"strings"
	"sync"

	"github.com/pkoukk/tiktoken-go"
	tiktokenloader "github.com/pkoukk/tiktoken-go-loader"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

type Chunker struct {
	maxTokens int
	overlap   int
	enc       *tiktoken.Tiktoken
}

var setLoader sync.Once

// New builds a chunker using the cl100k_base encoding, loaded from embedded data so no network is needed.
func New(maxTokens, overlap int) (*Chunker, error) {
	if maxTokens <= 0 || overlap < 0 || overlap >= maxTokens {
		return nil, fmt.Errorf("chunker: need maxTokens > overlap >= 0, got %d and %d", maxTokens, overlap)
	}
	setLoader.Do(func() { tiktoken.SetBpeLoader(tiktokenloader.NewOfflineLoader()) })
	enc, err := tiktoken.GetEncoding("cl100k_base")
	if err != nil {
		return nil, fmt.Errorf("chunker: load encoding: %w", err)
	}
	return &Chunker{maxTokens: maxTokens, overlap: overlap, enc: enc}, nil
}

type section struct {
	heading string
	body    string
}

func (c *Chunker) Chunk(source, text string) ([]domain.DocChunk, error) {
	var out []domain.DocChunk
	for _, s := range splitSections(text) {
		for _, piece := range c.packSection(s) {
			out = append(out, domain.DocChunk{
				Source:     source,
				Index:      len(out),
				Content:    piece,
				TokenCount: c.count(piece),
				Heading:    s.heading,
			})
		}
	}
	return out, nil
}

func (c *Chunker) count(s string) int {
	return len(c.enc.Encode(s, nil, nil))
}

// splitSections cuts at Markdown headings, ignoring '#' lines inside fenced code blocks.
func splitSections(text string) []section {
	var out []section
	cur := section{}
	var body strings.Builder
	inFence := false
	hasContent := false
	flush := func() {
		if b := strings.TrimSpace(body.String()); b != "" && hasContent {
			cur.body = b
			out = append(out, cur)
		}
		body.Reset()
		hasContent = false
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
		}
		if !inFence && isHeading(trimmed) {
			flush()
			cur = section{heading: strings.TrimSpace(strings.TrimLeft(trimmed, "#"))}
		} else if trimmed != "" {
			hasContent = true
		}
		body.WriteString(line)
		body.WriteByte('\n')
	}
	flush()
	return out
}

func isHeading(line string) bool {
	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	return n >= 1 && n <= 6 && (len(line) == n || line[n] == ' ')
}

// packSection greedily packs paragraphs up to maxTokens. Continuation chunks repeat the heading and
// start with the last overlap tokens of the previous chunk so no passage loses its context.
func (c *Chunker) packSection(s section) []string {
	if c.count(s.body) <= c.maxTokens {
		return []string{s.body}
	}
	var header string
	if s.heading != "" {
		header = s.heading
	}
	// Reserve room for the carried header and overlap, plus a few tokens for the joining newlines.
	unitLimit := c.maxTokens - c.count(header) - c.overlap - 4
	var units []string
	for _, p := range strings.Split(s.body, "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			units = append(units, c.splitLong(p, unitLimit)...)
		}
	}

	var chunks, cur []string
	fresh := true
	for _, u := range units {
		if !fresh && c.count(strings.Join(append(cur, u), "\n\n")) > c.maxTokens {
			chunks = append(chunks, strings.Join(cur, "\n\n"))
			cur = nil
			if header != "" {
				cur = append(cur, header)
			}
			if t := c.tail(chunks[len(chunks)-1], c.overlap); t != "" {
				cur = append(cur, t)
			}
			fresh = true
		}
		cur = append(cur, u)
		fresh = false
	}
	if !fresh {
		chunks = append(chunks, strings.Join(cur, "\n\n"))
	}
	return chunks
}

// splitLong breaks a paragraph larger than limit tokens into token windows.
func (c *Chunker) splitLong(p string, limit int) []string {
	if limit < 1 {
		limit = 1
	}
	toks := c.enc.Encode(p, nil, nil)
	if len(toks) <= limit {
		return []string{p}
	}
	var out []string
	for i := 0; i < len(toks); i += limit {
		out = append(out, strings.TrimSpace(strings.ToValidUTF8(c.enc.Decode(toks[i:min(i+limit, len(toks))]), "")))
	}
	return out
}

func (c *Chunker) tail(s string, n int) string {
	if n == 0 {
		return ""
	}
	toks := c.enc.Encode(s, nil, nil)
	if len(toks) <= n {
		return ""
	}
	return strings.TrimSpace(strings.ToValidUTF8(c.enc.Decode(toks[len(toks)-n:]), ""))
}
