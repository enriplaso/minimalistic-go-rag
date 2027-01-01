package rag

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type fakeEmbedder struct{ err error }

func (f fakeEmbedder) Embed(context.Context, []string) ([][]float32, error) {
	return [][]float32{{1, 2}}, f.err
}

type fakeStore struct {
	chunks []Chunk
	err    error
}

func (f fakeStore) Search(_ context.Context, _ []float32, limit int) ([]Chunk, error) {
	return slices.Clone(f.chunks[:min(limit, len(f.chunks))]), f.err
}

// fakeChat answers with fixed tokens and records the prompt.
type fakeChat struct {
	msgs []Message
	err  error
}

func (f *fakeChat) Stream(_ context.Context, msgs []Message, onToken func(string) error) error {
	f.msgs = msgs
	for _, token := range []string{"30", " days"} {
		if err := onToken(token); err != nil {
			return err
		}
	}
	return f.err
}

var testChunks = []Chunk{
	{DocPath: "hr.md", Heading: "Leave > Vacation", Text: "30 days per year", Score: 0.8},
	{DocPath: "travel.md", Text: "By train", Score: 0.6},
	{DocPath: "hr.md", Heading: "Leave > Sick", Text: "Call us", Score: 0.5},
	{DocPath: "office.md", Text: "Printer", Score: 0.3},
	{DocPath: "other.md", Text: "Beyond TopK", Score: 0.9},
}

// ask returns what the service sent, in order.
func ask(e Embedder, s VectorStore, c ChatModel, history ...Message) (events []string, err error) {
	svc := NewService(e, s, c, Options{TopK: 4, MinScore: 0.5, CompanyName: "ACME"})
	err = svc.Ask(context.Background(), "How many days?", history,
		func(sources []string) error {
			events = append(events, "sources: "+strings.Join(sources, ","))
			return nil
		},
		func(token string) error {
			events = append(events, token)
			return nil
		})
	return events, err
}

func TestAsk(t *testing.T) {
	chat := &fakeChat{}
	history := []Message{{RoleUser, "Hi"}, {RoleAssistant, "Hello!"}}
	events, err := ask(fakeEmbedder{}, fakeStore{chunks: testChunks}, chat, history...)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"sources: hr.md,travel.md", "30", " days"}; !reflect.DeepEqual(events, want) {
		t.Errorf("events = %q, want %q", events, want)
	}

	if len(chat.msgs) != 4 || chat.msgs[0].Role != RoleSystem || !strings.Contains(chat.msgs[0].Content, "ACME") {
		t.Fatalf("unexpected messages: %+v", chat.msgs)
	}
	if !reflect.DeepEqual(chat.msgs[1:3], history) {
		t.Errorf("history = %+v, want %+v", chat.msgs[1:3], history)
	}
	want := "Documents:\n\n[hr.md: Leave > Vacation]\n30 days per year\n\n[travel.md]\nBy train\n\n" +
		"[hr.md: Leave > Sick]\nCall us\n\nQuestion: How many days?\n\n" + reminder
	if got := chat.msgs[3]; got.Role != RoleUser || got.Content != want {
		t.Errorf("question = %+v, want %q", got, want)
	}
}

func TestAskWithoutMatches(t *testing.T) {
	chat := &fakeChat{}
	events, err := ask(fakeEmbedder{}, fakeStore{}, chat)
	if err != nil {
		t.Fatal(err)
	}
	if events[0] != "sources: " || !strings.Contains(chat.msgs[1].Content, "no matching documents") {
		t.Errorf("events = %q, messages = %+v", events, chat.msgs)
	}
}

func TestAskReturnsErrors(t *testing.T) {
	wantErr := errors.New("down")
	tests := []struct {
		name string
		e    fakeEmbedder
		s    fakeStore
		c    *fakeChat
	}{
		{"embedder", fakeEmbedder{err: wantErr}, fakeStore{}, &fakeChat{}},
		{"store", fakeEmbedder{}, fakeStore{err: wantErr}, &fakeChat{}},
		{"chat", fakeEmbedder{}, fakeStore{}, &fakeChat{err: wantErr}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ask(tt.e, tt.s, tt.c); !errors.Is(err, wantErr) {
				t.Errorf("err = %v, want %v", err, wantErr)
			}
		})
	}
}

func TestRecentKeepsLatestMessages(t *testing.T) {
	long := strings.Repeat("ö", maxHistoryChars-5)
	history := []Message{{RoleUser, "oldest"}, {RoleAssistant, long}, {RoleUser, "last"}}
	if got := recent(history); !reflect.DeepEqual(got, history[1:]) {
		t.Errorf("got %d messages, want the last 2", len(got))
	}
	if got := recent(nil); len(got) != 0 {
		t.Errorf("got %v, want none", got)
	}
}
