// Package vendorarchive reads the deterministic gzip-compressed tar archives
// in which AhdCode embeds pinned source for generated workspaces (the SQLite
// engine graph and the in-process GUI core). Reading is strict, so a damaged
// or unexpected archive can never write outside the workspace.
package vendorarchive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

// maxArchiveBytes bounds an archive's decompressed size.
const maxArchiveBytes = 64 << 20

// Read decodes archive into its files by name. Every entry must be a regular
// file with a clean, relative name under one of prefixes, named once; label
// names the archive in errors. The result must contain vendor/modules.txt
// when "vendor/" is one of the prefixes.
func Read(archive []byte, label string, prefixes ...string) (map[string][]byte, error) {
	compressed, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("the embedded %s archive is damaged: %v", label, err)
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
			return nil, fmt.Errorf("the embedded %s archive is damaged: %v", label, err)
		}
		if header.Typeflag != tar.TypeReg || !fs.ValidPath(header.Name) || !hasPrefix(header.Name, prefixes) {
			return nil, fmt.Errorf("the embedded %s archive has an unexpected entry %q", label, header.Name)
		}
		if _, seen := files[header.Name]; seen {
			return nil, fmt.Errorf("the embedded %s archive repeats %q", label, header.Name)
		}
		total += header.Size
		if header.Size < 0 || total > maxArchiveBytes {
			return nil, fmt.Errorf("the embedded %s archive is larger than expected", label)
		}
		content, err := io.ReadAll(io.LimitReader(reader, header.Size))
		if err != nil || int64(len(content)) != header.Size {
			return nil, fmt.Errorf("the embedded %s archive is truncated at %q", label, header.Name)
		}
		files[header.Name] = content
	}
	for _, prefix := range prefixes {
		if prefix == "vendor/" {
			if _, ok := files["vendor/modules.txt"]; !ok {
				return nil, fmt.Errorf("the embedded %s archive has no vendor/modules.txt", label)
			}
		}
	}
	return files, nil
}

func hasPrefix(name string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
