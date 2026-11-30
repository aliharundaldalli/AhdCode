// Package sqlitevendor embeds the exact pinned source of the SQLite engine's
// dependency graph (github.com/ncruces/go-sqlite3, its wasm2go-translated
// SQLite in github.com/ncruces/go-sqlite3-wasm/v5, github.com/ncruces/julianday
// and golang.org/x/sys) for programs built with `ahdcode build --inprocess`.
// Such a program links the engine itself instead of talking to the ahdsqlite
// helper process, and still builds with -mod=vendor and GOPROXY=off: nothing
// is fetched over the network or read from the local module cache.
//
// Unlike the other vendored trees the source is stored as one deterministic
// gzip-compressed tar archive (about 2 MB instead of 14 MB of Go source; most
// of it is the translated SQLite amalgamation). It was produced once, at
// AhdCode development time, by `go mod vendor` in a throwaway module that
// requires github.com/ncruces/go-sqlite3 at the version in AhdCode's go.mod,
// then archived with sorted names, mode 0644 and zero timestamps.
// TestSQLiteVendorMatchesTheMainModule keeps the versions in step with go.mod.
//
// See THIRD_PARTY_NOTICES_SQLITE.md for the licenses of the vendored code.
package sqlitevendor

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

// Archive is vendor.tar.gz: vendor/modules.txt plus every vendored package's
// source, each entry a regular file whose name starts with "vendor/".
//
//go:embed vendor.tar.gz
var Archive []byte

// Requires lists the go.mod require lines of the vendored graph.
var Requires = []string{
	"github.com/ncruces/go-sqlite3 v0.35.4",
	"github.com/ncruces/go-sqlite3-wasm/v5 v5.0.35304 // indirect",
	"github.com/ncruces/julianday v1.0.0 // indirect",
	"golang.org/x/sys v0.47.0 // indirect",
}

// GoSum is included for the same reason the other vendored trees carry one:
// a generated workspace that looks like an ordinary vendored module.
const GoSum = `github.com/ncruces/go-sqlite3 v0.35.4 h1:unjCk+lVaxMpD9hbVaZyDJviS5Unw1P03+HF0ROLlHo=
github.com/ncruces/go-sqlite3 v0.35.4/go.mod h1:dfbnrzPOLEIpCNZ1yDRkIG60pGxjDCwiEKj9A0lGWYE=
github.com/ncruces/go-sqlite3-wasm/v5 v5.0.35304 h1:Ck3GB9h+0n3hJqdhAeehOef3k5V+llGio1c2Dyk/W6w=
github.com/ncruces/go-sqlite3-wasm/v5 v5.0.35304/go.mod h1:gJyN6U50iis7mDt+rzRv8u9vUNr08NTD2p4fVonKn/Q=
github.com/ncruces/julianday v1.0.0 h1:fH0OKwa7NWvniGQtxdJRxAgkBMolni2BjDHaWTxqt7M=
github.com/ncruces/julianday v1.0.0/go.mod h1:Dusn2KvZrrovOMJuOt0TNXL6tB7U2E8kvza5fFc9G7g=
golang.org/x/sys v0.47.0 h1:o7XGOvZQCADBQQ4Y7VNq2dRWQR7JmOUW8Kxx4ZsNgWs=
golang.org/x/sys v0.47.0/go.mod h1:4GL1E5IUh+htKOUEOaiffhrAeqysfVGipDYzABqnCmw=
`

// maxArchiveBytes bounds the decompressed archive; the pinned tree is about
// 13 MB.
const maxArchiveBytes = 64 << 20

// Files decodes Archive into its files by name. It accepts only regular files
// under vendor/ with clean, relative names, so a damaged archive can never
// write outside the workspace's vendor directory.
func Files() (map[string][]byte, error) {
	compressed, err := gzip.NewReader(bytes.NewReader(Archive))
	if err != nil {
		return nil, fmt.Errorf("the embedded SQLite vendor archive is damaged: %v", err)
	}
	reader := tar.NewReader(compressed)
	files := map[string][]byte{}
	total := int64(0)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the embedded SQLite vendor archive is damaged: %v", err)
		}
		if header.Typeflag != tar.TypeReg || !fs.ValidPath(header.Name) || !strings.HasPrefix(header.Name, "vendor/") {
			return nil, fmt.Errorf("the embedded SQLite vendor archive has an unexpected entry %q", header.Name)
		}
		if _, seen := files[header.Name]; seen {
			return nil, fmt.Errorf("the embedded SQLite vendor archive repeats %q", header.Name)
		}
		total += header.Size
		if header.Size < 0 || total > maxArchiveBytes {
			return nil, errors.New("the embedded SQLite vendor archive is larger than expected")
		}
		content, err := io.ReadAll(io.LimitReader(reader, header.Size))
		if err != nil || int64(len(content)) != header.Size {
			return nil, fmt.Errorf("the embedded SQLite vendor archive is truncated at %q", header.Name)
		}
		files[header.Name] = content
	}
	if _, ok := files["vendor/modules.txt"]; !ok {
		return nil, errors.New("the embedded SQLite vendor archive has no vendor/modules.txt")
	}
	return files, nil
}
