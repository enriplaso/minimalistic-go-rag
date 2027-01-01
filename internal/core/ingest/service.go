package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
)

// embedBatchSize limits how many chunks are sent to the embedding model at once.
const embedBatchSize = 32

// Service indexes documents into the vector store.
type Service struct {
	// ports
	loader   Loader
	embedder Embedder
	store    VectorStore

	chunker Chunker // domain logic, not a port
}

// NewService returns a Service using the given ports and chunker.
func NewService(loader Loader, embedder Embedder, store VectorStore, chunker Chunker) *Service {
	return &Service{loader: loader, embedder: embedder, store: store, chunker: chunker}
}

// Options are the settings of a run.
type Options struct {
	Prune bool // delete stored documents that are no longer in the folder
}

// Stats counts the documents of a run.
type Stats struct {
	Indexed int // new or changed
	Skipped int // unchanged
	Deleted int // no longer in the folder
}

// IngestFolder indexes all documents of a folder, one at a time. It stops at the first error;
// the next run skips the documents that were already indexed.
func (s *Service) IngestFolder(ctx context.Context, folder string, opts Options) (Stats, error) {
	var stats Stats
	present := map[string]bool{}
	err := s.loader.Load(ctx, folder, func(doc Document) error {
		present[doc.Path] = true
		indexed, err := s.IngestDocument(ctx, doc)
		if err != nil {
			return err
		}
		if indexed {
			log.Printf("indexed %s", doc.Path)
			stats.Indexed++
		} else {
			stats.Skipped++
		}
		return nil
	})
	if err != nil {
		return stats, fmt.Errorf("ingest %s: %w", folder, err)
	}
	if opts.Prune {
		// Only now is it certain that every file of the folder was seen.
		stats.Deleted, err = s.prune(ctx, present)
		if err != nil {
			return stats, fmt.Errorf("prune: %w", err)
		}
	}
	return stats, nil
}

// prune deletes the stored documents that are not present, and returns how many.
func (s *Service) prune(ctx context.Context, present map[string]bool) (int, error) {
	if len(present) == 0 {
		// More likely a wrong or unmounted folder than the wish to delete everything.
		return 0, errors.New("the folder has no documents, so nothing was deleted")
	}
	stored, err := s.store.DocumentPaths(ctx)
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, path := range stored {
		if present[path] {
			continue
		}
		if err := s.store.Replace(ctx, path, nil); err != nil {
			return deleted, fmt.Errorf("delete %s: %w", path, err)
		}
		log.Printf("deleted %s", path)
		deleted++
	}
	return deleted, nil
}

// IngestDocument indexes one document, replacing its previous version.
// It reports false if the document is unchanged and was skipped.
func (s *Service) IngestDocument(ctx context.Context, doc Document) (bool, error) {
	sum := sha256.Sum256([]byte(doc.Content))
	hash := hex.EncodeToString(sum[:])

	stored, err := s.store.DocumentHash(ctx, doc.Path)
	if err != nil {
		return false, fmt.Errorf("look up %s: %w", doc.Path, err)
	}
	if stored == hash {
		return false, nil
	}

	var chunks []Chunk
	for i, p := range s.chunker.Split(doc.Content) {
		chunks = append(chunks, Chunk{
			ID:      chunkID(doc.Path, i),
			DocPath: doc.Path,
			DocHash: hash,
			Index:   i,
			Heading: p.Heading,
			Text:    p.Text,
		})
	}

	// Embed everything before touching the store, so that a failure keeps the old version.
	if err := s.embed(ctx, chunks); err != nil {
		return false, fmt.Errorf("embed %s: %w", doc.Path, err)
	}
	if err := s.store.Replace(ctx, doc.Path, chunks); err != nil {
		return false, fmt.Errorf("store %s: %w", doc.Path, err)
	}
	return true, nil
}

// embed sets the vector of every chunk.
func (s *Service) embed(ctx context.Context, chunks []Chunk) error {
	for start := 0; start < len(chunks); start += embedBatchSize {
		batch := chunks[start:min(start+embedBatchSize, len(chunks))]

		texts := make([]string, len(batch))
		for i, c := range batch {
			texts[i] = c.Text
			if c.Heading != "" {
				texts[i] = c.Heading + "\n\n" + c.Text
			}
		}
		vectors, err := s.embedder.Embed(ctx, texts)
		if err != nil {
			return err
		}
		if len(vectors) != len(batch) {
			return fmt.Errorf("got %d vectors for %d texts", len(vectors), len(batch))
		}
		for i := range batch {
			batch[i].Vector = vectors[i]
		}
	}
	return nil
}

// chunkID derives a stable ID, so that storing a chunk again overwrites it.
// It is a UUID (version 8, custom) because Qdrant only accepts UUIDs or integers.
func chunkID(docPath string, index int) string {
	b := sha256.Sum256([]byte(fmt.Sprintf("%s#%d", docPath, index)))
	b[6] = b[6]&0x0f | 0x80
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
