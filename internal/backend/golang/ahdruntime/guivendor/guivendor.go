// Package guivendor embeds what a program built with the in-process GUI
// (build.Options.InProcessGUI) links instead of starting the ahdgui and
// ahdgraphics helpers:
//
//	gui/core, gui/window              cmd/ahdgui's core and Ebitengine window driver
//	graphics/core, graphics/window    the same for cmd/ahdgraphics
//	host                              cmd/ahdgui/host, the shared window loop
//	identity                          cmd/ahdidentity (AhdCode's name and icon)
//	vendor                            the pinned dependency graph of all of them
//
// gui.tar.gz is produced by tooling/inprocess/sync_gui_archive.py at AhdCode
// development time; TestGUIArchiveMatchesTheHelpers fails when it no longer
// matches the helpers byte for byte. The versions are the ones
// cmd/ahdgui/go.mod resolves, so in-process windows behave and draw exactly
// as the helpers do. See THIRD_PARTY_NOTICES_GUI.md for the licenses.
package guivendor

import (
	_ "embed"
	"strings"

	"ahdcode/internal/backend/golang/ahdruntime/vendorarchive"
)

//go:embed gui.tar.gz
var Archive []byte

// Requires lists the go.mod require lines of the vendored graph. x/text,
// x/sys and x/sync are shared, at these same versions, with other trees;
// composing workspaces merge them.
var Requires = []string{
	"github.com/ebitengine/gomobile v0.0.0-20260820040257-d11f821a26a6 // indirect",
	"github.com/ebitengine/hideconsole v1.0.0 // indirect",
	"github.com/ebitengine/purego v0.11.0",
	"github.com/hajimehoshi/ebiten/v2 v2.10.2",
	"golang.org/x/image v0.45.0",
	"golang.org/x/sync v0.22.0 // indirect",
	"golang.org/x/sys v0.47.0 // indirect",
	"golang.org/x/text v0.41.0 // indirect",
}

// GoSum holds cmd/ahdgui/go.sum's lines for those versions.
const GoSum = `github.com/ebitengine/gomobile v0.0.0-20260820040257-d11f821a26a6 h1:Tnc3YtzxhgsvNdNrER9wWkGJbyjOwyUuzjUY5rZK72k=
github.com/ebitengine/gomobile v0.0.0-20260820040257-d11f821a26a6/go.mod h1:gwnFEwdzWZpNehgwkeK4756Ez58f58bXz6bgEAq+xqk=
github.com/ebitengine/hideconsole v1.0.0 h1:5J4U0kXF+pv/DhiXt5/lTz0eO5ogJ1iXb8Yj1yReDqE=
github.com/ebitengine/hideconsole v1.0.0/go.mod h1:hTTBTvVYWKBuxPr7peweneWdkUwEuHuB3C1R/ielR1A=
github.com/ebitengine/purego v0.11.0 h1:jhp/D+Nyv7UUW8HAcmcjt2N2rYrYi9m3SL21k0Ua/NI=
github.com/ebitengine/purego v0.11.0/go.mod h1:DCHPP08djqhNSoTfImcnHYQRZmd0qhakvrozqaEYhGQ=
github.com/hajimehoshi/ebiten/v2 v2.10.2 h1:uNMOpfb/pW7GQRMsSn/pxwrk9rNcgSaIdjKwFZS11LM=
github.com/hajimehoshi/ebiten/v2 v2.10.2/go.mod h1:47QNgyS/y2ZRkjVUvlGLx8a+F7MSjcn8/GsjcCZ9Rc8=
golang.org/x/image v0.45.0 h1:FMb1nTbH5H9vF55SriQHgFw5GnNL9Jg6L25BwXKzhB0=
golang.org/x/image v0.45.0/go.mod h1:n62x/7RqlwXDvGsSU4u6IUTUf6KghUZ9Bt7cG/T9Fx4=
golang.org/x/sync v0.22.0 h1:SZjpbeLmrCk4xhRSZFNZW5gFUeCeFgjekvI/+gfScek=
golang.org/x/sync v0.22.0/go.mod h1:9xrNwdLfx4jkKbNva9FpL6vEN7evnE43NNNJQ2LF3+0=
golang.org/x/sys v0.47.0 h1:o7XGOvZQCADBQQ4Y7VNq2dRWQR7JmOUW8Kxx4ZsNgWs=
golang.org/x/sys v0.47.0/go.mod h1:4GL1E5IUh+htKOUEOaiffhrAeqysfVGipDYzABqnCmw=
golang.org/x/text v0.41.0 h1:vz/seA0lnX87Othu2f/0L24RcgrXD9/YFTSuGjj3rH8=
golang.org/x/text v0.41.0/go.mod h1:jvf1O8ajNzZqhSrQBPbutR/EB83Cc0CFrezNQIwbb5M=
`

func read() (map[string][]byte, error) {
	return vendorarchive.Read(Archive, "GUI", "vendor/", "gui/", "graphics/", "host/", "identity/")
}

// Files returns the vendor/ tree.
func Files() (map[string][]byte, error) {
	return Under("vendor/")
}

// Under returns the archived files whose names start with prefix, keyed by
// the rest of the name ("gui/core/" gives "model.go", ...).
func Under(prefix string) (map[string][]byte, error) {
	all, err := read()
	if err != nil {
		return nil, err
	}
	selected := map[string][]byte{}
	for name, content := range all {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			if prefix == "vendor/" {
				rest = name
			}
			selected[rest] = content
		}
	}
	return selected, nil
}
