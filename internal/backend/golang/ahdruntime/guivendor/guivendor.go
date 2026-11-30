// Package guivendor embeds what a program built with the in-process GUI
// links instead of starting the ahdgui helper: the helper's engine-independent
// core (core/*.go, copied byte for byte from cmd/ahdgui) and the pinned source
// of the core's only third-party dependency, golang.org/x/image, with the
// golang.org/x/text and golang.org/x/sys packages it needs (vendor/...).
//
// gui.tar.gz is produced by tooling/inprocess/sync_gui_core.py at AhdCode
// development time; TestGUICoreArchiveMatchesTheHelper fails when it no
// longer matches cmd/ahdgui. The versions are the ones cmd/ahdgui/go.mod
// resolves, so the in-process core measures and draws text exactly as the
// helper does. See THIRD_PARTY_NOTICES_GUI.md for the licenses.
package guivendor

import (
	_ "embed"
	"strings"

	"ahdcode/internal/backend/golang/ahdruntime/vendorarchive"
)

//go:embed gui.tar.gz
var Archive []byte

// Requires lists the go.mod require lines of the vendored graph. x/text and
// x/sys are shared, at these same versions, with the PostgreSQL and SQLite
// trees; composing workspaces merge them.
var Requires = []string{
	"golang.org/x/image v0.45.0",
	"golang.org/x/sys v0.47.0 // indirect",
	"golang.org/x/text v0.41.0 // indirect",
}

// GoSum holds cmd/ahdgui/go.sum's lines for those versions.
const GoSum = `golang.org/x/image v0.45.0 h1:FMb1nTbH5H9vF55SriQHgFw5GnNL9Jg6L25BwXKzhB0=
golang.org/x/image v0.45.0/go.mod h1:n62x/7RqlwXDvGsSU4u6IUTUf6KghUZ9Bt7cG/T9Fx4=
golang.org/x/sys v0.47.0 h1:o7XGOvZQCADBQQ4Y7VNq2dRWQR7JmOUW8Kxx4ZsNgWs=
golang.org/x/sys v0.47.0/go.mod h1:4GL1E5IUh+htKOUEOaiffhrAeqysfVGipDYzABqnCmw=
golang.org/x/text v0.41.0 h1:vz/seA0lnX87Othu2f/0L24RcgrXD9/YFTSuGjj3rH8=
golang.org/x/text v0.41.0/go.mod h1:jvf1O8ajNzZqhSrQBPbutR/EB83Cc0CFrezNQIwbb5M=
`

// Files returns the vendor/ tree.
func Files() (map[string][]byte, error) {
	all, err := vendorarchive.Read(Archive, "GUI", "vendor/", "core/")
	if err != nil {
		return nil, err
	}
	for name := range all {
		if !strings.HasPrefix(name, "vendor/") {
			delete(all, name)
		}
	}
	return all, nil
}

// Core returns the helper's core sources by file name (canvas.go, ...).
func Core() (map[string][]byte, error) {
	all, err := vendorarchive.Read(Archive, "GUI", "vendor/", "core/")
	if err != nil {
		return nil, err
	}
	core := map[string][]byte{}
	for name, content := range all {
		if base, ok := strings.CutPrefix(name, "core/"); ok {
			core[base] = content
		}
	}
	return core, nil
}
