package ingest

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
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

func (f fakeStore) DocumentPaths(context.Context) ([]string, error) {
	return slices.Collect(maps.Keys(f)), nil
}

func (f fakeStore) Replace(_ context.Context, docPath string, chunks []Chunk) error {
	if len(chunks) == 0 {
		delete(f, docPath)
		return nil
	}
	f[docPath] = chunks
	return nil
}

func (f fakeStore) Rebuild(_ context.Context, fill func(VectorStore) error) error {
	target := fakeStore{}
	if err := fill(target); err != nil {
		return err
	}
	clear(f)
	maps.Copy(f, target)
	return nil
}

// fakeLocker fails with err, or calls fn without a lock.
type fakeLocker struct{ err error }

func (f fakeLocker) WithLock(ctx context.Context, fn func(context.Context) error) error {
	if f.err != nil {
		return f.err
	}
	return fn(ctx)
}

func ingestDocs(t *testing.T, e *fakeEmbedder, s fakeStore, docs ...Document) (Stats, error) {
	t.Helper()
	svc := NewService(fakeLoader(docs), e, s, fakeLocker{}, mustChunker(t, 100, 10))
	return svc.IngestFolder(context.Background(), "data", Options{})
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

func TestPrune(t *testing.T) {
	doc := Document{"hr.md", "30 days"}
	modelDown := &fakeEmbedder{err: errors.New("model down")}
	tests := []struct {
		name        string
		docs        []Document
		embedder    *fakeEmbedder
		prune       bool
		wantErr     bool
		wantDeleted bool
	}{
		{"deletes missing documents", []Document{doc}, &fakeEmbedder{}, true, false, true},
		{"off by default", []Document{doc}, &fakeEmbedder{}, false, false, false},
		{"empty folder", nil, &fakeEmbedder{}, true, true, false},
		{"incomplete run", []Document{doc}, modelDown, true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := fakeStore{"gone.md": {{DocHash: "old"}}}
			svc := NewService(fakeLoader(tt.docs), tt.embedder, store, fakeLocker{}, mustChunker(t, 100, 10))
			stats, err := svc.IngestFolder(context.Background(), "data", Options{Prune: tt.prune})
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, want an error: %v", err, tt.wantErr)
			}
			if _, stored := store["gone.md"]; stored == tt.wantDeleted || (stats.Deleted == 1) != tt.wantDeleted {
				t.Errorf("still stored: %v, stats = %+v, want deleted: %v", stored, stats, tt.wantDeleted)
			}
			if _, stored := store["hr.md"]; !tt.wantErr && !stored {
				t.Error("hr.md is missing")
			}
		})
	}
}

func TestRebuild(t *testing.T) {
	doc := Document{"hr.md", "30 days"}
	run := func(embedder *fakeEmbedder, docs ...Document) (Stats, fakeStore, error) {
		store := fakeStore{}
		if _, err := ingestDocs(t, &fakeEmbedder{}, store, doc, Document{"gone.md", "old"}); err != nil {
			t.Fatal(err)
		}
		svc := NewService(fakeLoader(docs), embedder, store, fakeLocker{}, mustChunker(t, 100, 10))
		stats, err := svc.IngestFolder(context.Background(), "data", Options{Rebuild: true})
		return stats, store, err
	}

	// Everything is indexed again, even if unchanged, and only the folder remains.
	stats, store, err := run(&fakeEmbedder{}, doc)
	if err != nil || stats != (Stats{Indexed: 1}) || len(store) != 1 || store["hr.md"] == nil {
		t.Errorf("stats = %+v, store = %v, err = %v", stats, store, err)
	}

	if _, store, err := run(&fakeEmbedder{err: errors.New("model down")}, doc); err == nil || len(store) != 2 {
		t.Errorf("failed rebuild: err = %v, store = %v, want the old content", err, store)
	}
	if _, store, err := run(&fakeEmbedder{}); !errors.Is(err, errNoDocuments) || len(store) != 2 {
		t.Errorf("empty folder: err = %v, store = %v, want the old content", err, store)
	}
}

func TestIngestNeedsLock(t *testing.T) {
	for _, opts := range []Options{{}, {Prune: true}, {Rebuild: true}} {
		store := fakeStore{"old.md": {{DocHash: "old"}}}
		svc := NewService(fakeLoader{{"hr.md", "30 days"}}, &fakeEmbedder{}, store,
			fakeLocker{err: ErrLocked}, mustChunker(t, 100, 10))
		if _, err := svc.IngestFolder(context.Background(), "data", opts); !errors.Is(err, ErrLocked) {
			t.Errorf("%+v: err = %v, want ErrLocked", opts, err)
		}
		if len(store) != 1 || store["old.md"] == nil {
			t.Errorf("%+v: the store was changed: %v", opts, store)
		}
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
