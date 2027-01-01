package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
)

// config holds the settings shared by both subcommands.
type config struct {
	Port         string
	LLMURL       string
	EmbedURL     string
	QdrantAddr   string
	Collection   string
	TopK         int
	MinScore     float64
	ChunkSize    int
	ChunkOverlap int
	CompanyName  string
	MaxChats     int
}

// loadConfig reads the environment, falling back to the defaults for unset or empty variables.
func loadConfig() (config, error) {
	cfg := config{
		Port:        env("PORT", "8080"),
		LLMURL:      env("LLM_URL", "http://llm:8080/v1"),
		EmbedURL:    env("EMBED_URL", "http://embed:8080/v1"),
		QdrantAddr:  env("QDRANT_ADDR", "qdrant:6334"),
		Collection:  env("COLLECTION", "company_docs"),
		CompanyName: env("COMPANY_NAME", "ACME"),
	}

	var errTopK, errScore, errSize, errOverlap, errChats error
	cfg.TopK, errTopK = envParse("TOP_K", 5, strconv.Atoi)
	cfg.MinScore, errScore = envParse("MIN_SCORE", 0.45, func(s string) (float64, error) {
		return strconv.ParseFloat(s, 64)
	})
	cfg.ChunkSize, errSize = envParse("CHUNK_SIZE", 1500, strconv.Atoi)
	cfg.ChunkOverlap, errOverlap = envParse("CHUNK_OVERLAP", 200, strconv.Atoi)
	cfg.MaxChats, errChats = envParse("MAX_CHATS", 12, strconv.Atoi)
	if err := errors.Join(errTopK, errScore, errSize, errOverlap, errChats); err != nil {
		return config{}, err
	}

	if cfg.TopK < 1 {
		return config{}, errors.New("TOP_K must be at least 1")
	}
	if cfg.MaxChats < 1 {
		return config{}, errors.New("MAX_CHATS must be at least 1")
	}
	if cfg.ChunkOverlap < 0 || cfg.ChunkOverlap >= cfg.ChunkSize {
		return config{}, errors.New("CHUNK_OVERLAP must be at least 0 and smaller than CHUNK_SIZE")
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envParse[T any](key string, fallback T, parse func(string) (T, error)) (T, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	parsed, err := parse(v)
	if err != nil {
		return fallback, fmt.Errorf("%s: %w", key, err)
	}
	return parsed, nil
}
