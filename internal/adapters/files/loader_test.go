package files

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
)

var _ ingest.Loader = (*Loader)(nil)

// writeFiles creates a temporary folder with the given files.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// load collects the documents passed to handle.
func load(ctx context.Context, folder string) ([]ingest.Document, error) {
	var docs []ingest.Document
	err := NewLoader().Load(ctx, folder, func(doc ingest.Document) error {
		docs = append(docs, doc)
		return nil
	})
	return docs, err
}

func TestLoad(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"b.txt":                "text",
		"hr/leave/vacation.md": "# Größe",
		"A.MD":                 "upper case extension",
		"scan.pdf":             "ignored",
		".hidden.md":           "ignored",
		".trash/old.md":        "ignored",
	})
	got, err := load(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []ingest.Document{
		{Path: "A.MD", Content: "upper case extension"},
		{Path: "b.txt", Content: "text"},
		{Path: "hr/leave/vacation.md", Content: "# Größe"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLoadEmptyFolder(t *testing.T) {
	docs, err := load(context.Background(), t.TempDir())
	if err != nil || len(docs) != 0 {
		t.Errorf("got %v, %v, want no documents and no error", docs, err)
	}
}

func TestLoadFailsIfNotAFolder(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.md": "text"})
	for _, name := range []string{"missing", "a.md"} {
		if _, err := load(context.Background(), filepath.Join(dir, name)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestLoadNamesFileWithWrongEncoding(t *testing.T) {
	dir := writeFiles(t, map[string]string{"latin1.txt": "Gr\xf6\xdfe"})
	_, err := load(context.Background(), dir)
	if err == nil || !strings.Contains(err.Error(), "latin1.txt") {
		t.Errorf("err = %v, want it to name the file", err)
	}
}

func TestLoadStopsWhenHandleFails(t *testing.T) {
	// The second file is invalid, so reading it would cause a different error.
	dir := writeFiles(t, map[string]string{"a.md": "text", "b.md": "\xff"})
	wantErr := errors.New("model down")
	err := NewLoader().Load(context.Background(), dir, func(ingest.Document) error { return wantErr })
	if !errors.Is(err, wantErr) {
		t.Errorf("err = %v, want %v", err, wantErr)
	}
}

func TestLoadStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := load(ctx, t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}
