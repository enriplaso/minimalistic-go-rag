//go:build integration

package llamacpp

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/rag"
)

// TestStreamWithRealModel needs a running model server, see docker-compose.dev.yml:
//
//	LLM_URL=http://localhost:8081/v1 go test -tags=integration ./internal/adapters/llamacpp
func TestStreamWithRealModel(t *testing.T) {
	url := os.Getenv("LLM_URL")
	if url == "" {
		t.Skip("LLM_URL is not set")
	}
	var tokens []string
	msgs := []rag.Message{{Role: rag.RoleUser, Content: "Count from 1 to 5, in digits."}}
	err := NewChat(url).Stream(context.Background(), msgs, func(token string) error {
		tokens = append(tokens, token)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if answer := strings.Join(tokens, ""); len(tokens) < 2 || !strings.Contains(answer, "5") {
		t.Errorf("answer = %q in %d parts, want several parts counting to 5", answer, len(tokens))
	}
}
