package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A phone application is the same program as a library: the generated
// package main becomes ahdapp with a Start function, ahdmobile exposes the
// entry points the activity calls, the host's mobile entry file is present,
// and nothing is left in the root package.
func TestMobileWorkspaceLayout(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "app.ahd")
	os.WriteFile(entry, []byte(`bring GUI
from GUI bring (Window, Container, Button)
window: Window := GUI.window(title: "Phone")
form: Container := window.column()
form.button("Go")
window.wait()
`), 0o600)
	result := Compile(entry)
	if result.HasErrors() {
		t.Fatal(result.Diagnostics)
	}
	workspace, failures := NewMobileWorkspace(result.Program, "Android")
	if len(failures) != 0 {
		t.Fatal(failures)
	}
	defer workspace.Close()
	root := workspace.Directory
	rootGo, _ := filepath.Glob(filepath.Join(root, "*.go"))
	if len(rootGo) != 0 {
		t.Fatalf("files left in the root package: %v", rootGo)
	}
	if _, err := os.Stat(filepath.Join(root, "vendor")); !os.IsNotExist(err) {
		t.Fatal("the vendor tree was kept")
	}
	appFiles, _ := filepath.Glob(filepath.Join(root, MobileAppPackage, "*.go"))
	if len(appFiles) < 10 {
		t.Fatalf("ahdapp has only %d files", len(appFiles))
	}
	for _, file := range appFiles {
		data, _ := os.ReadFile(file)
		text := string(data)
		if !strings.HasPrefix(text, "package ahdapp\n") && !strings.Contains(text, "\npackage ahdapp\n") || strings.Contains(text, "\npackage main\n") {
			t.Fatalf("%s has the wrong package clause", file)
		}
	}
	for path, want := range map[string]string{
		filepath.Join(MobileAppPackage, "ahdcode_mobile_start.go"):     "func Start() {\n\tAhdLiveOutput()\n\tmain()\n}",
		filepath.Join(MobileEntryPackage, "ahdmobile.go"):              "func Start(files, cache string) {",
		filepath.Join("ahdinprocess", "host", "main_mobile.go"):        "//go:build android || ios",
		filepath.Join("ahdinprocess", "host", "main_desktop.go"):       "//go:build !android && !ios",
		filepath.Join("ahdinprocess", "ahdgui", "inprocess_mobile.go"): "touchEvents = host.NextTouch",
		filepath.Join("ahdinprocess", "ahdgui", "inprocess_driver.go"): "func (w *window) Lifecycle(kind string)",
		"go.mod": "\ngo 1.26.0\n",
	} {
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || !strings.Contains(string(data), want) {
			t.Errorf("%s lacks %q (%v)", path, want, err)
		}
	}
	entrySource, _ := os.ReadFile(filepath.Join(root, MobileEntryPackage, "ahdmobile.go"))
	for _, want := range []string{"func OnPause() { host.Lifecycle(\"pause\") }", "func OnResume() { host.Lifecycle(\"resume\") }", "func Back() { host.Back() }", "func Touch(kind, id int, x, y float64) { host.Touch(kind, id, x, y) }", "os.Chdir(files)", "os.Setenv(\"TMPDIR\", cache)"} {
		if !strings.Contains(string(entrySource), want) {
			t.Errorf("ahdmobile lacks %q", want)
		}
	}
}

func TestRenamePackageMain(t *testing.T) {
	for input, want := range map[string]string{
		"package main\n\nfunc f() {}\n":                       "package ahdapp\n\nfunc f() {}\n",
		"//go:build linux\n\npackage main\n\nvar x = 1\n":     "//go:build linux\n\npackage ahdapp\n\nvar x = 1\n",
		"// a comment\npackage main\n// package main later\n": "// a comment\npackage ahdapp\n// package main later\n",
	} {
		if got, ok := renamePackageMain(input, "ahdapp"); !ok || got != want {
			t.Errorf("renamePackageMain(%q) = %q, %v", input, got, ok)
		}
	}
	if _, ok := renamePackageMain("package other\n", "ahdapp"); ok {
		t.Error("a file of another package was renamed")
	}
}
