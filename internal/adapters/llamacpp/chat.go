package llamacpp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/rag"
)

const (
	// temperature is low, because answers should stick to the documents.
	temperature = 0.1
	// maxAnswerTokens stops a model that keeps repeating itself.
	maxAnswerTokens = 512
)

// Chat generates answers using the /chat/completions endpoint.
type Chat struct {
	url    string
	client *http.Client
}

// NewChat returns a Chat for the API at baseURL, e.g. "http://llm:8080/v1".
func NewChat(baseURL string) *Chat {
	return &Chat{
		url: strings.TrimRight(baseURL, "/") + "/chat/completions",
		// No timeout, as it would include the whole answer. The caller's context limits it.
		client: &http.Client{},
	}
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Messages    []chatMessage `json:"messages"`
	Stream      bool          `json:"stream"`
	Temperature float64       `json:"temperature"`
	MaxTokens   int           `json:"max_tokens"`
}

type chatEvent struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Stream calls onToken with each part of the answer, as soon as it is available.
func (c *Chat) Stream(ctx context.Context, msgs []rag.Message, onToken func(string) error) error {
	request := chatRequest{Stream: true, Temperature: temperature, MaxTokens: maxAnswerTokens}
	for _, m := range msgs {
		request.Messages = append(request.Messages, chatMessage{Role: string(m.Role), Content: m.Content})
	}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("chat API: %s: %s", resp.Status, bytes.TrimSpace(msg))
	}

	// The answer is a series of "data: <JSON>" lines, ending with "data: [DONE]".
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		data, ok := strings.CutPrefix(lines.Text(), "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			return nil
		}
		var event chatEvent
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return fmt.Errorf("chat API: decode event: %w", err)
		}
		if event.Error != nil {
			return fmt.Errorf("chat API: %s", event.Error.Message)
		}
		if len(event.Choices) > 0 && event.Choices[0].Delta.Content != "" {
			if err := onToken(event.Choices[0].Delta.Content); err != nil {
				return err
			}
		}
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("chat API: %w", err)
	}
	return errors.New("chat API: the answer ended unexpectedly")
}
