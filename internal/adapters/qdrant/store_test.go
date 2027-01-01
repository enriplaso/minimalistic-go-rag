package qdrant

import "github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"

var _ ingest.VectorStore = (*Store)(nil)
