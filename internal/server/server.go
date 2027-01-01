// Package server is the driving adapter: HTTP handlers and SSE streaming.
package server

import (
	"context"
	"net/http"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/rag"
)

// Asker answers questions. It is implemented by rag.Service.
type Asker interface {
	Ask(ctx context.Context, question string, history []rag.Message,
		onSources func([]string) error, onToken func(string) error) error
}

// New returns the HTTP handler of the service. It accepts up to maxChats questions at the
// same time, including those that wait for the model, and rejects further ones.
func New(asker Asker, maxChats int) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("POST /api/chat", chatHandler(asker, maxChats))
	return mux
}
