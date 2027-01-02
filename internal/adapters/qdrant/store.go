package qdrant

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
)

// Payload fields stored with each vector.
const (
	fieldDocPath = "doc_path"
	fieldDocHash = "doc_hash"
	fieldIndex   = "chunk_index"
	fieldHeading = "heading"
	fieldText    = "text"
)

// scrollPageSize is how many chunks are listed per request.
const scrollPageSize = 1000

// upsertBatchSize keeps requests well below the message size limit of gRPC.
const upsertBatchSize = 100

// Store keeps chunks in a Qdrant collection.
type Store struct {
	client   *qdrant.Client
	alias    string
	baseName string // start of the name of new collections
	created  string // name of the collection that this Store created, if any
}

// New returns a Store that accesses its collection through the given alias.
// The collection is created when the first chunks are stored.
func New(client *qdrant.Client, alias string) *Store {
	return &Store{client: client, alias: alias, baseName: alias}
}

// DocumentHash returns the stored hash of a document, or "" if it isn't stored.
func (s *Store) DocumentHash(ctx context.Context, docPath string) (string, error) {
	// Replace writes s the first chunk last, so its hash stands for a complete document.
	points, err := s.client.Scroll(ctx, &qdrant.ScrollPoints{
		CollectionName: s.alias,
		Filter: &qdrant.Filter{Must: []*qdrant.Condition{
			qdrant.NewMatch(fieldDocPath, docPath),
			qdrant.NewMatchInt(fieldIndex, 0),
		}},
		Limit:       qdrant.PtrOf(uint32(1)),
		WithPayload: qdrant.NewWithPayloadInclude(fieldDocHash),
	})
	if status.Code(err) == codes.NotFound {
		return "", nil // nothing was ingested yet
	}
	if err != nil {
		return "", err
	}
	if len(points) == 0 {
		return "", nil
	}
	return points[0].GetPayload()[fieldDocHash].GetStringValue(), nil
}

// DocumentPaths returns the path of every stored document, in any order.
func (s *Store) DocumentPaths(ctx context.Context) ([]string, error) {
	// Go through all chunks, not just the first ones, to include documents
	// that were only stored partially.
	seen := map[string]bool{}
	var offset *qdrant.PointId
	for {
		points, next, err := s.client.ScrollAndOffset(ctx, &qdrant.ScrollPoints{
			CollectionName: s.alias,
			Offset:         offset,
			Limit:          qdrant.PtrOf(uint32(scrollPageSize)),
			WithPayload:    qdrant.NewWithPayloadInclude(fieldDocPath),
		})
		if status.Code(err) == codes.NotFound {
			return nil, nil // nothing was ingested yet
		}
		if err != nil {
			return nil, err
		}
		for _, p := range points {
			seen[p.GetPayload()[fieldDocPath].GetStringValue()] = true
		}
		if next == nil {
			return slices.Collect(maps.Keys(seen)), nil
		}
		offset = next
	}
}

// Replace swaps all chunks of a document for the given ones, which may be none.
//
// The new chunks overwrite the old ones, because their IDs only depend on the path and
// the index. The first chunk is written last: if anything fails before that,
// DocumentHash still returns the old hash and the next run tries again.
func (s *Store) Replace(ctx context.Context, docPath string, chunks []ingest.Chunk) error {
	if len(chunks) == 0 {
		err := s.deleteFrom(ctx, docPath, 0)
		if status.Code(err) == codes.NotFound {
			return nil // nothing was ingested yet
		}
		return err
	}

	if err := s.ensureCollection(ctx, len(chunks[0].Vector)); err != nil {
		return err
	}
	rest := chunks[1:]
	for len(rest) > 0 {
		n := min(upsertBatchSize, len(rest))
		if err := s.upsert(ctx, rest[:n]); err != nil {
			return err
		}
		rest = rest[n:]
	}
	// The old version may have been longer.
	if err := s.deleteFrom(ctx, docPath, len(chunks)); err != nil {
		return err
	}
	return s.upsert(ctx, chunks[:1])
}

// ensureCollection creates the collection and its alias if they don't exist,
// and otherwise checks that vectors with the given number of dimensions fit.
func (s *Store) ensureCollection(ctx context.Context, dimensions int) error {
	info, err := s.client.GetCollectionInfo(ctx, s.alias)
	if err == nil {
		size := info.GetConfig().GetParams().GetVectorsConfig().GetParams().GetSize()
		if size != uint64(dimensions) {
			return fmt.Errorf("collection %s has vectors of %d dimensions, but the embedding model returns %d: "+
				"run ingest with --rebuild after changing the model", s.alias, size, dimensions)
		}
		return nil
	}
	if status.Code(err) != codes.NotFound {
		return err
	}

	// The alias always points to a dated collection, so that a rebuild can switch it.
	name := s.baseName + "_" + strings.ReplaceAll(time.Now().UTC().Format("20060102_150405.000"), ".", "_")
	err = s.client.CreateCollection(ctx, &qdrant.CreateCollection{
		CollectionName: name,
		VectorsConfig: qdrant.NewVectorsConfig(&qdrant.VectorParams{
			Size:     uint64(dimensions),
			Distance: qdrant.Distance_Cosine,
		}),
	})
	if err != nil {
		return err
	}
	s.created = name
	// Chunks are looked up by document, which would be slow without an index.
	_, err = s.client.CreateFieldIndex(ctx, &qdrant.CreateFieldIndexCollection{
		CollectionName: name,
		FieldName:      fieldDocPath,
		FieldType:      qdrant.FieldType_FieldTypeKeyword.Enum(),
		Wait:           qdrant.PtrOf(true),
	})
	if err != nil {
		return err
	}
	return s.client.CreateAlias(ctx, s.alias, name)
}

func (s *Store) upsert(ctx context.Context, chunks []ingest.Chunk) error {
	points := make([]*qdrant.PointStruct, len(chunks))
	for i, c := range chunks {
		points[i] = &qdrant.PointStruct{
			Id:      qdrant.NewID(c.ID),
			Vectors: qdrant.NewVectors(c.Vector...),
			Payload: qdrant.NewValueMap(map[string]any{
				fieldDocPath: c.DocPath,
				fieldDocHash: c.DocHash,
				fieldIndex:   c.Index,
				fieldHeading: c.Heading,
				fieldText:    c.Text,
			}),
		}
	}
	_, err := s.client.Upsert(ctx, &qdrant.UpsertPoints{
		CollectionName: s.alias,
		Points:         points,
		Wait:           qdrant.PtrOf(true),
	})
	return err
}

// deleteFrom deletes the chunks of a document whose index is at least first.
func (s *Store) deleteFrom(ctx context.Context, docPath string, first int) error {
	_, err := s.client.Delete(ctx, &qdrant.DeletePoints{
		CollectionName: s.alias,
		Points: qdrant.NewPointsSelectorFilter(&qdrant.Filter{Must: []*qdrant.Condition{
			qdrant.NewMatch(fieldDocPath, docPath),
			qdrant.NewRange(fieldIndex, &qdrant.Range{Gte: qdrant.PtrOf(float64(first))}),
		}}),
		Wait: qdrant.PtrOf(true),
	})
	return err
}
