//go:build integration

package llamacpp

import (
	"context"
	"os"
	"testing"
)

// TestEmbedWithRealModel needs a running model server, see docker-compose.dev.yml:
//
//	EMBED_URL=http://localhost:8082/v1 go test -tags=integration ./internal/adapters/llamacpp
func TestEmbedWithRealModel(t *testing.T) {
	url := os.Getenv("EMBED_URL")
	if url == "" {
		t.Skip("EMBED_URL is not set")
	}
	v, err := NewEmbedder(url).Embed(context.Background(), []string{
		"How many vacation days do I get?",
		"Mitarbeiter haben 30 Tage Urlaub pro Jahr.",
		"The printer is on the second floor.",
	})
	if err != nil {
		t.Fatal(err)
	}
	// llama.cpp returns normalized vectors, so the dot product is the cosine similarity.
	related, unrelated := dot(v[0], v[1]), dot(v[0], v[2])
	t.Logf("%d dimensions, related %.2f, unrelated %.2f", len(v[0]), related, unrelated)
	if related <= unrelated {
		t.Error("the question should be closer to the sentence about vacation")
	}
}

func dot(a, b []float32) float32 {
	var sum float32
	for i := range a {
		sum += a[i] * b[i]
	}
	return sum
}
