package llamacpp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// embedTimeout is generous, because a full batch can take minutes on a slow CPU.
const embedTimeout = 5 * time.Minute

// Embedder turns texts into vectors using the /embeddings endpoint.
type Embedder struct {
	url    string
	client *http.Client
}

// NewEmbedder returns an Embedder for the API at baseURL, e.g. "http://embed:8080/v1".
func NewEmbedder(baseURL string) *Embedder {
	return &Embedder{
		url:    strings.TrimRight(baseURL, "/") + "/embeddings",
		client: &http.Client{Timeout: embedTimeout},
	}
}

type embedRequest struct {
	Input []string `json:"input"`
}

type embedResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

// Embed returns one vector per text, in the same order.
func (e *Embedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}

	body, err := json.Marshal(embedRequest{Input: texts})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// The body explains the problem, e.g. that a text is too long for the model.
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("embeddings API: %s: %s", resp.Status, bytes.TrimSpace(msg))
	}

	var result embedResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("embeddings API: decode response: %w", err)
	}

	// The API numbers the vectors, so don't rely on their order.
	vectors := make([][]float32, len(texts))
	for _, d := range result.Data {
		if d.Index < 0 || d.Index >= len(vectors) {
			return nil, fmt.Errorf("embeddings API: unexpected index %d for %d texts", d.Index, len(texts))
		}
		vectors[d.Index] = d.Embedding
	}
	for i, v := range vectors {
		if len(v) == 0 {
			return nil, fmt.Errorf("embeddings API: no vector for text %d of %d", i+1, len(texts))
		}
	}
	return vectors, nil
}
