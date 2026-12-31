// Command ragserver is the single binary of the service, with the subcommands serve and ingest.
package main

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/enriplaso/minimalistic-go-rag/internal/server"
)

const usage = "usage: ragserver serve | ragserver ingest <folder> [--prune] [--rebuild]"

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}

	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	switch args[0] {
	case "serve":
		return serve(cfg)
	case "ingest":
		return errors.New("ingest: not implemented yet")
	default:
		return errors.New(usage)
	}
}

func serve(cfg config) error {
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           server.New(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("listening on %s", srv.Addr)
	return srv.ListenAndServe()
}
