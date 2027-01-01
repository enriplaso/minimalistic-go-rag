package rag

import (
	"context"
	"fmt"
	"slices"
)

// Options are the settings of a Service.
type Options struct {
	TopK        int     // chunks retrieved per question
	MinScore    float32 // minimum similarity for a chunk to be used
	CompanyName string  // used in the prompt
}

// Service answers questions using the ingested documents.
type Service struct {
	// ports
	embedder Embedder
	store    VectorStore
	chat     ChatModel

	opts Options
}

// NewService returns a Service using the given ports.
func NewService(embedder Embedder, store VectorStore, chat ChatModel, opts Options) *Service {
	return &Service{embedder: embedder, store: store, chat: chat, opts: opts}
}

// Ask answers a question. It calls onSources once, with the paths of the documents used
// (possibly none), and then onToken with each part of the answer.
func (s *Service) Ask(ctx context.Context, question string, history []Message,
	onSources func([]string) error, onToken func(string) error) error {

	chunks, err := s.retrieve(ctx, question)
	if err != nil {
		return err
	}
	if err := onSources(sources(chunks)); err != nil {
		return err
	}
	msgs := buildPrompt(s.opts.CompanyName, question, history, chunks)
	if err := s.chat.Stream(ctx, msgs, onToken); err != nil {
		return fmt.Errorf("generate answer: %w", err)
	}
	return nil
}

// retrieve returns the chunks that are similar enough to the question, best first.
func (s *Service) retrieve(ctx context.Context, question string) ([]Chunk, error) {
	vectors, err := s.embedder.Embed(ctx, []string{question})
	if err != nil {
		return nil, fmt.Errorf("embed question: %w", err)
	}
	if len(vectors) != 1 {
		return nil, fmt.Errorf("embed question: got %d vectors", len(vectors))
	}
	found, err := s.store.Search(ctx, vectors[0], s.opts.TopK)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	return slices.DeleteFunc(found, func(c Chunk) bool { return c.Score < s.opts.MinScore }), nil
}

// sources returns the path of each document once, best match first.
func sources(chunks []Chunk) []string {
	paths := []string{}
	for _, c := range chunks {
		if !slices.Contains(paths, c.DocPath) {
			paths = append(paths, c.DocPath)
		}
	}
	return paths
}
