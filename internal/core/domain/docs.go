package domain

type DocChunk struct {
	Source      string
	Index       int
	Content     string
	TokenCount  int
	Heading     string
	ContentHash string
}

type ScoredChunk struct {
	Chunk DocChunk
	Score float64
}
