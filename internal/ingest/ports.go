package ingest

import "context"

// Document is a source file to be indexed.
type Document struct {
	// Path identifies the document. It must be relative to the ingested folder and
	// slash-separated, so that IDs are the same on every machine.
	Path    string
	Content string
}

// Chunk is a piece of a document, as stored in the vector store.
type Chunk struct {
	ID      string // UUID derived from the document path and Index
	DocPath string
	DocHash string // SHA-256 of the whole document
	Index   int
	Heading string // heading path, e.g. "Leave > Vacation"; may be empty
	Text    string
	Vector  []float32
}

// Loader reads the documents of a folder.
type Loader interface {
	Load(ctx context.Context, folder string) ([]Document, error)
}

// Embedder returns one vector per text, in the same order.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// VectorStore stores the chunks of documents.
type VectorStore interface {
	// DocumentHash returns the stored hash of a document, or "" if it isn't stored.
	DocumentHash(ctx context.Context, docPath string) (string, error)

	// Replace swaps all chunks of a document for the given ones, which may be none.
	// If it fails, DocumentHash must not return the new hash, or the next run
	// would skip an incomplete document.
	Replace(ctx context.Context, docPath string, chunks []Chunk) error
}
