// Command ragserver is the single binary of the service, with the subcommands serve and ingest.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/enriplaso/minimalistic-go-rag/internal/adapters/files"
	"github.com/enriplaso/minimalistic-go-rag/internal/adapters/llamacpp"
	"github.com/enriplaso/minimalistic-go-rag/internal/adapters/qdrant"
	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
	"github.com/enriplaso/minimalistic-go-rag/internal/core/rag"
	"github.com/enriplaso/minimalistic-go-rag/internal/server"
)

const usage = "usage: ragserver serve | ragserver ingest <folder> [--prune] [--rebuild]"

// shutdownTimeout is how long running requests may take to finish when the server stops.
const shutdownTimeout = 10 * time.Second

func main() {
	// Ctrl+C and "docker stop" cancel the context.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	switch {
	case args[0] == "serve" && len(args) == 1:
		return runServe(ctx, cfg)
	case args[0] == "ingest":
		folder, opts, err := parseIngestArgs(args[1:])
		if err != nil {
			return err
		}
		return runIngest(ctx, cfg, folder, opts)
	default:
		return errors.New(usage)
	}
}

// parseIngestArgs accepts the folder and the options in any order.
func parseIngestArgs(args []string) (folder string, opts ingest.Options, err error) {
	for _, arg := range args {
		switch {
		case arg == "--prune":
			opts.Prune = true
		case arg == "--rebuild":
			opts.Rebuild = true
		case folder == "" && arg != "" && !strings.HasPrefix(arg, "-"):
			folder = arg
		default:
			return "", ingest.Options{}, errors.New(usage)
		}
	}
	if folder == "" {
		return "", ingest.Options{}, errors.New(usage)
	}
	return folder, opts, nil
}

func runServe(ctx context.Context, cfg config) error {
	client, err := qdrant.NewClient(cfg.QdrantAddr)
	if err != nil {
		return err
	}
	defer client.Close()

	svc := rag.NewService(
		llamacpp.NewEmbedder(cfg.EmbedURL),
		qdrant.New(client, cfg.Collection),
		llamacpp.NewChat(cfg.LLMURL),
		rag.Options{TopK: cfg.TopK, MinScore: float32(cfg.MinScore), CompanyName: cfg.CompanyName},
	)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.New(svc, cfg.MaxChats),
		ReadHeaderTimeout: 10 * time.Second,
	}

	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Printf("listening on %s", srv.Addr)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
		log.Print("shutting down")
		// ctx is already cancelled, so the shutdown needs its own.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

func runIngest(ctx context.Context, cfg config, folder string, opts ingest.Options) error {
	chunker, err := ingest.NewMarkdownChunker(cfg.ChunkSize, cfg.ChunkOverlap)
	if err != nil {
		return err
	}
	client, err := qdrant.NewClient(cfg.QdrantAddr)
	if err != nil {
		return err
	}
	defer client.Close()

	svc := ingest.NewService(
		files.NewLoader(),
		llamacpp.NewEmbedder(cfg.EmbedURL),
		qdrant.New(client, cfg.Collection),
		qdrant.NewLocker(client, cfg.Collection),
		chunker,
	)

	start := time.Now()
	stats, err := svc.IngestFolder(ctx, folder, opts)
	log.Printf("%d documents indexed, %d unchanged, %d deleted, in %s",
		stats.Indexed, stats.Skipped, stats.Deleted, time.Since(start).Round(time.Millisecond))
	if err == nil && stats == (ingest.Stats{}) {
		log.Printf("nothing to index: no .md or .txt files found in %s", folder)
	}
	return err
}
