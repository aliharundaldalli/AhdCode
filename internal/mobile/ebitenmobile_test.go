package mobile

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The SHA-256 of each file of cmd/ebitenmobile in Ebitengine v2.10.2.
var upstreamEbitenmobile = map[string]string{
	"main.go":                       "1d712bb45a387eb5d1a561da400e475ee066442539c7b689c150e82e67a902a9",
	"gomobile.go":                   "918adc05c3215ac0edd55bbeead8d489e842a6311a0d4a24367b5a455b163ad5",
	"gobind.go":                     "8daf29f2a3b0c566c9f3e571a6555b1b5c18519ba5978c455b4baacdbab8fa4a",
	"_files/EbitenSurfaceView.java": "96f84ef417ec1f276e50f81471464b89653d65ffc52c9522cc767514ad02acea",
	"_files/EbitenView.java":        "9cfcbe837788ed897b05b4bba16750c3c6d0dc796c71d90da4601f0d4da1e497",
	"_files/EbitenViewController.h": "24717b855354e9d1e7fbce9f314b3151827110e6a7578eea7cb545a1c6eae475",
	"_files/EbitenViewController.m": "add32844f6c6c62750bf663b02f5a01e416f92a22ef11850dc3ff2bb091683b2",
}

// upstreamStartTextInput undoes AhdCode's changes to EbitenView.java.
func upstreamStartTextInput(text string) string {
	for _, change := range [][2]string{
		{`        // AhdCode change (see internal/mobile/ebitenmobile/README.md): a
        // commit starts a new session, and each session posts a seed. When
        // several are posted before the UI thread runs them, only the newest
        // is applied: an older seed would overwrite letters the keyboard has
        // typed into the buffer since, and the next edit would then be read
        // as their deletion.
        latestSeedGeneration = generation;
`, ""},
		{`                if (generation != latestSeedGeneration) {
                    return;
                }
`, ""},
		{`                // AhdCode change: a seed equal to the buffer, the usual case
                // after a commit, leaves the buffer (and the input method's
                // view of it) alone.
                if (!editText.getText().toString().equals(text)) {
                    editText.setText(text);
                }
`, "                editText.setText(text);\n"},
		{`

    // latestSeedGeneration is the generation of the newest seed requested;
    // see startTextInput. Written on the caller's thread, read on the UI
    // thread.
    private volatile long latestSeedGeneration = -1;`, ""},
	} {
		text = strings.Replace(text, change[0], change[1], 1)
	}
	return text
}

// AhdCode's copy of the binding tool is upstream's, except for the two
// documented changes in EbitenView.startTextInput.
func TestEbitenmobileCopyDiffersOnlyInStartTextInput(t *testing.T) {
	directory := t.TempDir()
	if err := WriteEbitenmobile(directory); err != nil {
		t.Fatal(err)
	}
	for name, want := range upstreamEbitenmobile {
		data, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("%s was not written: %v", name, err)
		}
		text := string(data)
		if name == "_files/EbitenView.java" {
			if !strings.Contains(text, "if (generation != latestSeedGeneration)") || !strings.Contains(text, "if (!editText.getText().toString().equals(text))") {
				t.Fatal("EbitenView.java lacks AhdCode's changes")
			}
			text = upstreamStartTextInput(text)
		}
		sum := sha256.Sum256([]byte(text))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s differs from Ebitengine v2.10.2 beyond the documented changes (sha256 %s)", name, got)
		}
	}
	entries, _ := os.ReadDir(directory)
	if len(entries) != 4 { // main.go, gomobile.go, gobind.go, _files
		t.Errorf("unexpected files written: %v", entries)
	}
}
