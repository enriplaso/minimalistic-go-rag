// Package server is the driving adapter: HTTP handlers and SSE streaming.
package server

import "net/http"

// New returns the HTTP handler of the service.
func New() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return mux
}
