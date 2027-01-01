package rag

import "context"

// Embedder returns one vector per text, in the same order.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// VectorStore finds chunks by similarity.
type VectorStore interface {
	// Search returns the chunks most similar to vector, best first.
	// It returns none if nothing was ingested yet.
	Search(ctx context.Context, vector []float32, limit int) ([]Chunk, error)
}

// ChatModel writes answers.
type ChatModel interface {
	// Stream calls onToken with each part of the answer, as soon as it is available.
	// It stops at the first error, including those returned by onToken.
	Stream(ctx context.Context, msgs []Message, onToken func(string) error) error
}
