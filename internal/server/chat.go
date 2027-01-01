package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/rag"
)

const (
	maxBodyBytes    = 256 << 10
	maxMessageChars = 1000 // leaves room for the documents in the context of the model
	answerTimeout   = 5 * time.Minute

	retryAfterSeconds = "10" // suggested to clients when all slots are taken
)

type chatRequest struct {
	Message string `json:"message"`
	History []struct {
		Role    rag.Role `json:"role"`
		Content string   `json:"content"`
	} `json:"history"`
}

func chatHandler(asker Asker, maxChats int) http.HandlerFunc {
	slots := make(chan struct{}, maxChats)
	return func(w http.ResponseWriter, r *http.Request) {
		question, history, err := parseChatRequest(w, r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		// Only now, so that a client that sends its request slowly doesn't occupy a slot.
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.Header().Set("Retry-After", retryAfterSeconds)
			writeError(w, http.StatusServiceUnavailable, "too many questions at the moment, please try again")
			return
		}

		// The context is also cancelled when the client disconnects, which stops the model.
		ctx, cancel := context.WithTimeout(r.Context(), answerTimeout)
		defer cancel()

		events := &eventWriter{w: w}
		err = asker.Ask(ctx, question, history,
			func(sources []string) error {
				return events.send("sources", map[string][]string{"sources": sources})
			},
			func(token string) error {
				return events.send("token", map[string]string{"text": token})
			})
		if r.Context().Err() != nil {
			return // the client is gone
		}
		if err != nil {
			// The details are only for the operator, not for the client.
			log.Printf("chat: %v", err)
			const msg = "the answer could not be generated"
			if !events.started {
				writeError(w, http.StatusBadGateway, msg)
				return
			}
			events.send("error", map[string]string{"error": msg})
			return
		}
		events.send("done", struct{}{})
	}
}

func parseChatRequest(w http.ResponseWriter, r *http.Request) (string, []rag.Message, error) {
	var req chatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
		return "", nil, errors.New("the body must be valid JSON of at most 256 KB")
	}
	question := strings.TrimSpace(req.Message)
	if question == "" {
		return "", nil, errors.New("message is required")
	}
	if utf8.RuneCountInString(question) > maxMessageChars {
		return "", nil, fmt.Errorf("message must have at most %d characters", maxMessageChars)
	}
	var history []rag.Message
	for _, m := range req.History {
		// Clients must not be able to add system messages.
		if m.Role != rag.RoleUser && m.Role != rag.RoleAssistant {
			return "", nil, errors.New(`the role in history must be "user" or "assistant"`)
		}
		history = append(history, rag.Message{Role: m.Role, Content: m.Content})
	}
	return question, history, nil
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// eventWriter writes Server-Sent Events.
type eventWriter struct {
	w       http.ResponseWriter
	started bool
}

// send writes an event and delivers it to the client immediately.
func (e *eventWriter) send(name string, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if !e.started {
		e.started = true
		e.w.Header().Set("Content-Type", "text/event-stream")
		e.w.Header().Set("Cache-Control", "no-cache")
		e.w.Header().Set("X-Accel-Buffering", "no") // tells nginx not to hold back events
	}
	if _, err := fmt.Fprintf(e.w, "event: %s\ndata: %s\n\n", name, payload); err != nil {
		return err
	}
	return http.NewResponseController(e.w).Flush()
}
