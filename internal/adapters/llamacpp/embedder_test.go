package llamacpp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
)

var _ ingest.Embedder = (*Embedder)(nil)

// fakeAPI answers every request with the given status and body.
func fakeAPI(t *testing.T, status int, body string) *Embedder {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return NewEmbedder(srv.URL)
}

func TestEmbedSendsTexts(t *testing.T) {
	var got embedRequest
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		io.WriteString(w, `{"data": [{"index": 0, "embedding": [1]}, {"index": 1, "embedding": [2]}]}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	texts := []string{"Größe", "two"}
	// A trailing slash in the URL must not matter.
	if _, err := NewEmbedder(srv.URL+"/v1/").Embed(context.Background(), texts); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Input, texts) {
		t.Errorf("sent %q, want %q", got.Input, texts)
	}
}

func TestEmbedReturnsVectorsInOrder(t *testing.T) {
	e := fakeAPI(t, http.StatusOK, `{"data": [{"index": 1, "embedding": [3, 4]}, {"index": 0, "embedding": [1, 2]}]}`)
	got, err := e.Embed(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]float32{{1, 2}, {3, 4}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestEmbedErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"API error", 500, `{"error": {"message": "input is too large"}}`, "input is too large"},
		{"invalid JSON", 200, `<html>`, "decode response"},
		{"missing vector", 200, `{"data": [{"index": 0, "embedding": [1]}]}`, "no vector for text 2 of 2"},
		{"unknown index", 200, `{"data": [{"index": 2, "embedding": [1]}]}`, "unexpected index 2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := fakeAPI(t, tt.status, tt.body).Embed(context.Background(), []string{"a", "b"})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestEmbedStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fakeAPI(t, 200, `{}`).Embed(ctx, []string{"a"}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestEmbedNothing(t *testing.T) {
	got, err := NewEmbedder("http://unused.invalid").Embed(context.Background(), nil)
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v, want no vectors and no request", got, err)
	}
}
