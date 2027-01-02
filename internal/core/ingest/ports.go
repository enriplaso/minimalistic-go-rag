package ingest

import (
	"context"
	"errors"
)

// Loader reads the documents of a folder.
type Loader interface {
	// Load calls handle for one document at a time, so that only one is in memory.
	// It stops at the first error, including those returned by handle.
	Load(ctx context.Context, folder string, handle func(Document) error) error
}

// Embedder returns one vector per text, in the same order.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// VectorStore stores the chunks of documents.
type VectorStore interface {
	// DocumentHash returns the stored hash of a document, or "" if it isn't stored.
	DocumentHash(ctx context.Context, docPath string) (string, error)

	// DocumentPaths returns the path of every stored document, in any order.
	DocumentPaths(ctx context.Context) ([]string, error)

	// Replace swaps all chunks of a document for the given ones, which may be none.
	// If it fails, DocumentHash must not return the new hash, or the next run
	// would skip an incomplete document.
	Replace(ctx context.Context, docPath string, chunks []Chunk) error
}

// RebuildableStore is a VectorStore whose whole content can be replaced at once.
type RebuildableStore interface {
	VectorStore

	// Rebuild calls fill with an empty store. If fill succeeds, the new content replaces
	// the old one in a single step. Otherwise it is discarded and the old content stays.
	Rebuild(ctx context.Context, fill func(VectorStore) error) error
}

// ErrLocked means that another ingest is running.
var ErrLocked = errors.New("another ingest is running")

// Locker makes sure that only one ingest runs at a time, on any machine.
type Locker interface {
	// WithLock calls fn while holding the lock, and returns its error. It returns ErrLocked
	// without calling fn if another ingest is running. The context passed to fn is
	// cancelled if the lock is lost.
	WithLock(ctx context.Context, fn func(context.Context) error) error
}
