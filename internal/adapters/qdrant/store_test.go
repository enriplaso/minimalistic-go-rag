package qdrant

import (
	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
	"github.com/enriplaso/minimalistic-go-rag/internal/core/rag"
)

var (
	_ ingest.RebuildableStore = (*Store)(nil)
	_ ingest.Locker           = (*Locker)(nil)
	_ rag.VectorStore         = (*Store)(nil)
)
