package main

import (
	"context"
	"strings"
	"testing"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
)

func TestRunRejectsInvalidArguments(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"unknown"},
		{"serve", "extra"},
		{"ingest"},
		{"ingest", "--prune"},
		{"ingest", "./data", "./more"},
		{"ingest", "./data", "--unknown"},
	} {
		if err := run(context.Background(), args); err == nil || !strings.HasPrefix(err.Error(), "usage:") {
			t.Errorf("%q: err = %v, want the usage", args, err)
		}
	}
}

func TestParseIngestArgs(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want ingest.Options
	}{
		{[]string{"./data"}, ingest.Options{}},
		{[]string{"./data", "--prune"}, ingest.Options{Prune: true}},
		{[]string{"--rebuild", "./data"}, ingest.Options{Rebuild: true}},
	} {
		folder, opts, err := parseIngestArgs(tt.args)
		if err != nil || folder != "./data" || opts != tt.want {
			t.Errorf("%q: got %q, %+v, %v", tt.args, folder, opts, err)
		}
	}
}

func TestLoadConfig(t *testing.T) {
	t.Setenv("TOP_K", "7")
	t.Setenv("MIN_SCORE", "")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TopK != 7 || cfg.MinScore != 0.45 {
		t.Errorf("TopK = %d, MinScore = %v, want 7 and the default 0.45", cfg.TopK, cfg.MinScore)
	}

	for key, value := range map[string]string{"TOP_K": "0", "MAX_CHATS": "0", "CHUNK_SIZE": "abc", "CHUNK_OVERLAP": "1500"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("err = %v, want it to name %s", err, key)
			}
		})
	}
}
