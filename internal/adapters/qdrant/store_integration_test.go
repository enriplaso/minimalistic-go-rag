//go:build integration

package qdrant

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/qdrant/go-client/qdrant"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
	"github.com/enriplaso/minimalistic-go-rag/internal/core/rag"
)

// The tests need a running Qdrant, see docker-compose.dev.yml:
//
//	QDRANT_ADDR=localhost:6334 go test -tags=integration ./internal/adapters/qdrant

// newTestStore returns a Store with its own alias, whose collections are deleted afterwards.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	addr := os.Getenv("QDRANT_ADDR")
	if addr == "" {
		t.Skip("QDRANT_ADDR is not set")
	}
	client, err := NewClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Parallel() // every test has its own collections
	alias := "test_" + rand.Text()
	t.Cleanup(func() {
		defer client.Close()
		names, err := client.ListCollections(context.Background())
		if err != nil {
			t.Error(err)
		}
		for _, name := range names {
			if strings.HasPrefix(name, alias+"_") {
				if err := client.DeleteCollection(context.Background(), name); err != nil {
					t.Error(err)
				}
			}
		}
	})
	return New(client, alias)
}

// newChunks returns n chunks of a document. The numbers identify the document in the IDs.
func newChunks(doc, n int, hash string) []ingest.Chunk {
	chunks := make([]ingest.Chunk, n)
	for i := range chunks {
		chunks[i] = ingest.Chunk{
			ID:      fmt.Sprintf("00000000-0000-8000-8000-%04d%08d", doc, i),
			DocPath: docPath(doc),
			DocHash: hash,
			Index:   i,
			Heading: "Leave > Vacation",
			Text:    fmt.Sprintf("%s text %d", hash, i),
			Vector:  []float32{1, float32(i), 0},
		}
	}
	return chunks
}

func docPath(doc int) string { return fmt.Sprintf("hr/größe %d.md", doc) }

// storedTexts returns the texts of a document by chunk index.
func storedTexts(t *testing.T, s *Store, doc int) map[int]string {
	t.Helper()
	points, err := s.client.Scroll(context.Background(), &qdrant.ScrollPoints{
		CollectionName: s.alias,
		Filter:         &qdrant.Filter{Must: []*qdrant.Condition{qdrant.NewMatch(fieldDocPath, docPath(doc))}},
		Limit:          qdrant.PtrOf(uint32(1000)),
		WithPayload:    qdrant.NewWithPayload(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	texts := map[int]string{}
	for _, p := range points {
		texts[int(p.Payload[fieldIndex].GetIntegerValue())] = p.Payload[fieldText].GetStringValue()
	}
	return texts
}

func wantHash(t *testing.T, s *Store, doc int, want string) {
	t.Helper()
	got, err := s.DocumentHash(context.Background(), docPath(doc))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("hash of document %d = %q, want %q", doc, got, want)
	}
}

func replace(t *testing.T, s *Store, doc int, chunks []ingest.Chunk) {
	t.Helper()
	if err := s.Replace(context.Background(), docPath(doc), chunks); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyStore(t *testing.T) {
	s := newTestStore(t)
	wantHash(t, s, 1, "")
	replace(t, s, 1, nil)
	wantHash(t, s, 1, "")
}

func TestReplace(t *testing.T) {
	s := newTestStore(t)
	replace(t, s, 1, newChunks(1, 2*upsertBatchSize+5, "old"))
	replace(t, s, 2, newChunks(2, 3, "other"))
	wantHash(t, s, 1, "old")
	if n := len(storedTexts(t, s, 1)); n != 2*upsertBatchSize+5 {
		t.Errorf("stored %d chunks, want %d", n, 2*upsertBatchSize+5)
	}

	// A shorter version must leave nothing of the old one behind.
	replace(t, s, 1, newChunks(1, 2, "new"))
	wantHash(t, s, 1, "new")
	if got, want := storedTexts(t, s, 1), map[int]string{0: "new text 0", 1: "new text 1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	replace(t, s, 1, nil)
	wantHash(t, s, 1, "")
	if got := storedTexts(t, s, 1); len(got) != 0 {
		t.Errorf("got %v, want nothing", got)
	}

	wantHash(t, s, 2, "other")
	if n := len(storedTexts(t, s, 2)); n != 3 {
		t.Errorf("the other document has %d chunks, want 3", n)
	}
}

func TestFailedReplaceKeepsOldHash(t *testing.T) {
	s := newTestStore(t)
	replace(t, s, 1, newChunks(1, 2, "old"))

	chunks := newChunks(1, 3, "new")
	chunks[2].Vector = []float32{1} // rejected by Qdrant
	if err := s.Replace(context.Background(), docPath(1), chunks); err == nil {
		t.Fatal("expected an error")
	}
	wantHash(t, s, 1, "old")
}

func TestReplaceRejectsOtherDimensions(t *testing.T) {
	s := newTestStore(t)
	replace(t, s, 1, newChunks(1, 2, "old"))

	chunks := newChunks(1, 1, "new")
	chunks[0].Vector = []float32{1, 2}
	err := s.Replace(context.Background(), docPath(1), chunks)
	if err == nil || !strings.Contains(err.Error(), "--rebuild") {
		t.Errorf("err = %v, want it to ask for a rebuild", err)
	}
	if n := len(storedTexts(t, s, 1)); n != 2 {
		t.Errorf("%d chunks left, want the old 2", n)
	}
}

func TestDocumentPaths(t *testing.T) {
	s := newTestStore(t)
	paths := func() []string {
		t.Helper()
		got, err := s.DocumentPaths(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		return got
	}
	if got := paths(); len(got) != 0 {
		t.Errorf("got %q from an empty store, want nothing", got)
	}

	replace(t, s, 1, newChunks(1, scrollPageSize+5, "v1")) // more than a page
	replace(t, s, 2, newChunks(2, 1, "v1"))
	// A document whose first chunk was never written.
	if err := s.upsert(context.Background(), newChunks(3, 2, "v1")[1:]); err != nil {
		t.Fatal(err)
	}
	if got, want := paths(), []string{docPath(1), docPath(2), docPath(3)}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRebuild(t *testing.T) {
	s := newTestStore(t)
	// onlyCollection fails if there are leftovers of a rebuild.
	onlyCollection := func() string {
		t.Helper()
		names, err := s.client.ListCollections(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		names = slices.DeleteFunc(names, func(n string) bool { return !strings.HasPrefix(n, s.alias+"_") })
		if len(names) != 1 {
			t.Fatalf("collections = %q, want exactly one", names)
		}
		return names[0]
	}
	ctx := context.Background()

	// The first ingest can be a rebuild.
	if err := s.Rebuild(ctx, func(target ingest.VectorStore) error {
		return target.Replace(ctx, docPath(1), newChunks(1, 2, "old"))
	}); err != nil {
		t.Fatal(err)
	}
	wantHash(t, s, 1, "old")
	first := onlyCollection()

	// Another number of dimensions stands for another embedding model.
	chunks := newChunks(2, 1, "new")
	chunks[0].Vector = []float32{1, 2}

	// A cancelled rebuild changes nothing and leaves nothing behind.
	cancelled, cancel := context.WithCancel(ctx)
	err := s.Rebuild(cancelled, func(target ingest.VectorStore) error {
		if err := target.Replace(ctx, docPath(2), chunks); err != nil {
			return err
		}
		cancel()
		return cancelled.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	wantHash(t, s, 1, "old")
	if got := onlyCollection(); got != first {
		t.Errorf("collection = %s, want still %s", got, first)
	}

	// A crashed rebuild left a collection behind.
	crashed := &Store{client: s.client, alias: s.alias + "_rebuild", baseName: s.baseName}
	replace(t, crashed, 3, newChunks(3, 1, "crashed"))

	err = s.Rebuild(ctx, func(target ingest.VectorStore) error {
		if hash, err := target.DocumentHash(ctx, docPath(3)); err != nil || hash != "" {
			t.Errorf("the new store is not empty: %q, %v", hash, err)
		}
		if err := target.Replace(ctx, docPath(2), chunks); err != nil {
			return err
		}
		wantHash(t, s, 1, "old") // still in use during the rebuild
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantHash(t, s, 1, "")
	wantHash(t, s, 2, "new")
	if onlyCollection() == first {
		t.Error("the old collection is still in use")
	}
}

func TestSearch(t *testing.T) {
	s := newTestStore(t)
	search := func() []rag.Chunk {
		t.Helper()
		chunks, err := s.Search(context.Background(), []float32{2, 0, 0}, 2)
		if err != nil {
			t.Fatal(err)
		}
		return chunks
	}
	if got := search(); len(got) != 0 {
		t.Errorf("got %v from an empty store, want nothing", got)
	}

	replace(t, s, 1, newChunks(1, 3, "v1")) // vectors (1,0,0), (1,1,0) and (1,2,0)
	got := search()
	if len(got) != 2 {
		t.Fatalf("got %d chunks, want 2", len(got))
	}
	if got[0].Score < 0.999 || got[1].Score > 0.72 {
		t.Errorf("scores = %v and %v, want about 1 and 0.71", got[0].Score, got[1].Score)
	}
	got[0].Score = 0
	if want := (rag.Chunk{DocPath: docPath(1), Heading: "Leave > Vacation", Text: "v1 text 0"}); got[0] != want {
		t.Errorf("got %+v, want %+v", got[0], want)
	}
}
