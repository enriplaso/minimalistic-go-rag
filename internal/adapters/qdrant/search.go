package qdrant

import (
	"context"

	"github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/rag"
)

// Search returns the chunks most similar to vector, best first.
// It returns none if nothing was ingested yet.
func (s *Store) Search(ctx context.Context, vector []float32, limit int) ([]rag.Chunk, error) {
	points, err := s.client.Query(ctx, &qdrant.QueryPoints{
		CollectionName: s.alias,
		Query:          qdrant.NewQueryDense(vector),
		Limit:          qdrant.PtrOf(uint64(limit)),
		WithPayload:    qdrant.NewWithPayloadInclude(fieldDocPath, fieldHeading, fieldText),
	})
	if status.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	chunks := make([]rag.Chunk, len(points))
	for i, p := range points {
		payload := p.GetPayload()
		chunks[i] = rag.Chunk{
			DocPath: payload[fieldDocPath].GetStringValue(),
			Heading: payload[fieldHeading].GetStringValue(),
			Text:    payload[fieldText].GetStringValue(),
			Score:   p.GetScore(),
		}
	}
	return chunks, nil
}
