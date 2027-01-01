package ingest

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
)

type fakeLoader []Document

func (f fakeLoader) Load(_ context.Context, _ string, handle func(Document) error) error {
	for _, doc := range f {
		if err := handle(doc); err != nil {
			return err
		}
	}
	return nil
}

// fakeEmbedder returns the length of each text as its vector.
type fakeEmbedder struct {
	calls [][]string
	err   error
}

func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.calls = append(f.calls, texts)
	if f.err != nil {
		return nil, f.err
	}
	vectors := make([][]float32, len(texts))
	for i, t := range texts {
		vectors[i] = []float32{float32(len(t))}
	}
	return vectors, nil
}

type fakeStore map[string][]Chunk

func (f fakeStore) DocumentHash(_ context.Context, docPath string) (string, error) {
	if chunks := f[docPath]; len(chunks) > 0 {
		return chunks[0].DocHash, nil
	}
	return "", nil
}

func (f fakeStore) Replace(_ context.Context, docPath string, chunks []Chunk) error {
	f[docPath] = chunks
	return nil
}

func ingestDocs(t *testing.T, e *fakeEmbedder, s fakeStore, docs ...Document) (Stats, error) {
	t.Helper()
	svc := NewService(fakeLoader(docs), e, s, mustChunker(t, 100, 10))
	return svc.IngestFolder(context.Background(), "data")
}

func TestIngestStoresNewDocument(t *testing.T) {
	embedder, store := &fakeEmbedder{}, fakeStore{}
	stats, err := ingestDocs(t, embedder, store, Document{"hr.md", "# Leave\n30 days\n# Travel\nBy train"})
	if err != nil {
		t.Fatal(err)
	}
	if stats != (Stats{Indexed: 1}) {
		t.Errorf("stats = %+v", stats)
	}

	chunks := store["hr.md"]
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	c := chunks[1]
	if c.DocPath != "hr.md" || c.Index != 1 || c.Heading != "Travel" || c.Text != "By train" || c.DocHash == "" {
		t.Errorf("unexpected chunk: %+v", c)
	}
	embedded := embedder.calls[0][1]
	if embedded != "Travel\n\nBy train" {
		t.Errorf("embedded %q, want the heading and the text", embedded)
	}
	if len(c.Vector) != 1 || c.Vector[0] != float32(len(embedded)) {
		t.Errorf("chunk has the wrong vector: %v", c.Vector)
	}
}

func TestIngestSkipsUnchangedDocument(t *testing.T) {
	embedder, store := &fakeEmbedder{}, fakeStore{}
	doc := Document{"hr.md", "30 days"}
	if _, err := ingestDocs(t, embedder, store, doc); err != nil {
		t.Fatal(err)
	}
	stats, err := ingestDocs(t, embedder, store, doc, Document{"new.md", "text"})
	if err != nil {
		t.Fatal(err)
	}
	if stats != (Stats{Indexed: 1, Skipped: 1}) {
		t.Errorf("stats = %+v", stats)
	}
	if len(embedder.calls) != 2 {
		t.Errorf("embedder called %d times, want 2", len(embedder.calls))
	}
}

func TestIngestReplacesChangedDocument(t *testing.T) {
	embedder, store := &fakeEmbedder{}, fakeStore{}
	for _, content := range []string{"# A\none\n# B\ntwo", "# A\nchanged"} {
		if _, err := ingestDocs(t, embedder, store, Document{"hr.md", content}); err != nil {
			t.Fatal(err)
		}
	}
	if chunks := store["hr.md"]; len(chunks) != 1 || chunks[0].Text != "changed" {
		t.Errorf("unexpected chunks: %+v", chunks)
	}
}

func TestIngestKeepsOldVersionWhenEmbeddingFails(t *testing.T) {
	store := fakeStore{"hr.md": {{DocHash: "old", Text: "old"}}}
	wantErr := errors.New("model down")
	_, err := ingestDocs(t, &fakeEmbedder{err: wantErr}, store, Document{"hr.md", "new"})
	if !errors.Is(err, wantErr) {
		t.Errorf("err = %v, want %v", err, wantErr)
	}
	if store["hr.md"][0].Text != "old" {
		t.Error("the old version was replaced")
	}
}

func TestIngestEmbedsInBatches(t *testing.T) {
	embedder, store := &fakeEmbedder{}, fakeStore{}
	content := strings.Repeat("# H\ntext\n", embedBatchSize+1)
	if _, err := ingestDocs(t, embedder, store, Document{"hr.md", content}); err != nil {
		t.Fatal(err)
	}
	if len(embedder.calls) != 2 || len(embedder.calls[1]) != 1 {
		t.Errorf("got %d calls, want a full batch and one of a single text", len(embedder.calls))
	}
	for _, c := range store["hr.md"] {
		if c.Vector == nil {
			t.Fatalf("chunk %d has no vector", c.Index)
		}
	}
}

func TestChunkID(t *testing.T) {
	id := chunkID("hr.md", 0)
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) {
		t.Errorf("%s is not a version 8 UUID", id)
	}
	if id != chunkID("hr.md", 0) || id == chunkID("hr.md", 1) || id == chunkID("other.md", 0) {
		t.Error("the ID must depend on exactly the path and the index")
	}
}
