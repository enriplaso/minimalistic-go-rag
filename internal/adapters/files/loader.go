package files

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/enriplaso/minimalistic-go-rag/internal/core/ingest"
)

// Loader reads documents from the file system.
type Loader struct{}

// NewLoader returns a Loader.
func NewLoader() *Loader {
	return &Loader{}
}

// Load calls handle for each .md and .txt file of a folder and its subfolders, sorted by path.
// A file is only read after handle has finished with the previous one, so memory use
// depends on the largest file, not on the size of the folder.
//
// Hidden files and folders, whose names start with a dot, are ignored.
func (l *Loader) Load(ctx context.Context, folder string, handle func(ingest.Document) error) error {
	info, err := os.Stat(folder)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", folder)
	}

	// Paths of an fs.FS are relative and slash-separated on every system.
	fsys := os.DirFS(folder)
	return fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name != "." && strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !supported(name) {
			return nil
		}

		content, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		if !utf8.Valid(content) {
			return fmt.Errorf("%s is not UTF-8 encoded", name)
		}
		return handle(ingest.Document{Path: name, Content: string(content)})
	})
}

func supported(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".txt":
		return true
	}
	return false
}
