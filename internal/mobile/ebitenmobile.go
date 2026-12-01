package mobile

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ebitenmobileSource is Ebitengine's binding tool, cmd/ebitenmobile at
// v2.10.2 (Apache-2.0, see ebitenmobile/LICENSE), with the two changes to
// EbitenView.java described in ebitenmobile/README.md. Its Go files are
// stored with a .txt suffix so they are not part of AhdCode's own build.
//
//go:embed ebitenmobile
var ebitenmobileSource embed.FS

// WriteEbitenmobile writes the binding tool's source into directory as a
// package of the program's workspace, with its embedded files in _files.
func WriteEbitenmobile(directory string) error {
	return fs.WalkDir(ebitenmobileSource, "ebitenmobile", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative := strings.TrimPrefix(path, "ebitenmobile/")
		switch {
		case strings.HasSuffix(relative, ".go.txt"):
			relative = strings.TrimSuffix(relative, ".txt")
		case strings.HasPrefix(relative, "files/"):
			relative = "_files/" + strings.TrimPrefix(relative, "files/")
		default:
			return nil // LICENSE and README stay with AhdCode's source
		}
		data, err := ebitenmobileSource.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(directory, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
}
