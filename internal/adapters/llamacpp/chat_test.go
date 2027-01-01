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

	"github.com/enriplaso/minimalistic-go-rag/internal/core/rag"
)

var (
	_ rag.ChatModel = (*Chat)(nil)
	_ rag.Embedder  = (*Embedder)(nil)
)

const (
	eventStart = `data: {"choices":[{"delta":{"role":"assistant","content":null}}]}` + "\n\n"
	eventHello = `data: {"choices":[{"delta":{"content":"Hello"}}]}` + "\n\n"
	eventWorld = `data: {"choices":[{"delta":{"content":" Größe"}}]}` + "\n\n"
	eventEnd   = `data: {"choices":[{"finish_reason":"stop","delta":{}}]}` + "\n\n"
	eventDone  = "data: [DONE]\n\n"
)

// stream returns the tokens of a server with the given answer, and the request it received.
func stream(t *testing.T, status int, answer string) (tokens []string, got chatRequest, err error) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.WriteHeader(status)
		io.WriteString(w, answer)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	msgs := []rag.Message{{Role: rag.RoleSystem, Content: "Be brief"}, {Role: rag.RoleUser, Content: "Hi"}}
	err = NewChat(srv.URL+"/v1").Stream(context.Background(), msgs, func(token string) error {
		tokens = append(tokens, token)
		return nil
	})
	return tokens, got, err
}

func TestStream(t *testing.T) {
	tokens, got, err := stream(t, 200, eventStart+": comment\n\n"+eventHello+eventWorld+eventEnd+eventDone)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Hello", " Größe"}; !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens = %q, want %q", tokens, want)
	}
	want := []chatMessage{{"system", "Be brief"}, {"user", "Hi"}}
	if !reflect.DeepEqual(got.Messages, want) || !got.Stream {
		t.Errorf("request = %+v", got)
	}
}

func TestStreamErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		answer  string
		wantErr string
	}{
		{"API error", 400, `{"error":{"message":"exceeds the context size"}}`, "exceeds the context size"},
		{"error while answering", 200, eventHello + `data: {"error":{"message":"out of memory"}}` + "\n\n", "out of memory"},
		{"cut off", 200, eventHello, "ended unexpectedly"},
		{"invalid JSON", 200, "data: {\n\n", "decode event"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := stream(t, tt.status, tt.answer); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestStreamStopsWhenOnTokenFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, eventHello+eventWorld+eventDone)
	}))
	defer srv.Close()

	wantErr, calls := errors.New("client left"), 0
	err := NewChat(srv.URL).Stream(context.Background(), nil, func(string) error {
		calls++
		return wantErr
	})
	if !errors.Is(err, wantErr) || calls != 1 {
		t.Errorf("err = %v after %d calls, want %v after 1", err, calls, wantErr)
	}
}
