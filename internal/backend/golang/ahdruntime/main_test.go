package ahdruntime

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain removes the ahdsqlite helper that the persistent-session tests
// build once per test run, so repeated runs do not fill the temporary
// directory.
func TestMain(m *testing.M) {
	code := m.Run()
	if persistentHelperPath != "" {
		_ = os.RemoveAll(filepath.Dir(persistentHelperPath))
	}
	os.Exit(code)
}
