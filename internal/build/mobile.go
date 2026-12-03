package build

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	backend "ahdcode/internal/backend/golang"
	"ahdcode/internal/diagnostics"
)

// A phone application is a library, not an executable: the platform starts
// the process and calls into it. NewMobileWorkspace therefore turns the
// generated program (built in-process, with the GUI on the shared window
// loop) into two packages of the generated module:
//
//	ahdapp     the program, its runtime and hooks: the generated package main
//	           renamed, with Start to run its main
//	ahdmobile  the package the binding tool exposes to Java: it starts the
//	           program in the application's private folder and forwards the
//	           platform's pause, resume and back gesture to the window loop
//
// Nothing in the generated program itself changes; the desktop build of the
// same program is unaffected.
const (
	MobileAppPackage   = "ahdapp"
	MobileEntryPackage = "ahdmobile"
	// EbitenmobileModule is the binding tool AhdCode uses, at the Ebitengine
	// version the in-process GUI is vendored at.
	EbitenmobileModule = "github.com/hajimehoshi/ebiten/v2/cmd/ebitenmobile@v2.10.2"
)

const mobileStartSource = `package ahdapp

// Start runs the program. The mobile entry package calls it once per
// process; the program's body runs on its own goroutine (see
// AhdMainThreadHost) and Start returns at once. Every line the program
// writes reaches the platform's log as soon as it is written.
func Start() {
	AhdLiveOutput()
	main()
}
`

const mobileEntrySource = `// Package ahdmobile is the entry point of an AhdCode program on a phone. The
// application's Java code calls its functions; everything else is the
// program's own.
package ahdmobile

import (
	"os"
	"sync"

	app "ahdcodeprogram/ahdapp"
	host "ahdcodeprogram/ahdinprocess/host"
)

var startOnce sync.Once

// Start runs the program, once per process, with the application's private
// folders: files is the working folder (relative paths, such as a SQLite
// database name, are kept there) and cache holds temporary files. The
// activity calls it before it shows the program's view; a second activity
// in the same process finds the program already running.
func Start(files, cache string) {
	startOnce.Do(func() {
		if files != "" {
			_ = os.MkdirAll(files, 0o700)
			_ = os.Chdir(files)
			_ = os.Setenv("HOME", files)
		}
		if cache != "" {
			_ = os.Setenv("TMPDIR", cache)
		}
		app.Start()
	})
}

// OnPause reports that the platform paused the application.
func OnPause() { host.Lifecycle("pause") }

// OnResume reports that the platform resumed the application.
func OnResume() { host.Lifecycle("resume") }

// Back reports the system back gesture: it closes the top screen.
func Back() { host.Back() }

// Trace turns the window loop's trace on or off; it goes to the device log.
func Trace(on bool) { host.SetTrace(on) }

// Touch reports one touch event of the view, in order: kind 0 down, 1 move,
// 2 up, 3 cancel, for finger id at (x, y) in device-independent pixels.
func Touch(kind, id int, x, y float64) { host.Touch(kind, id, x, y) }

// InputSettled reports whether the window loop has handled every touch
// reported so far; the activity holds a key that arrives before then, so
// that it reaches the view the touch gave the focus to.
func InputSettled() bool { return host.TouchesSettled() }

// TextInput is the activity's text field, which holds the text of the
// focused GUI text field while the on-screen keyboard edits it. Its methods
// must return at once and act on the activity's thread, in call order;
// selections are in UTF-16 code units. After each one, and after every
// change the keyboard makes, the activity reports the whole field with
// TextState, tagged with the generation it last applied.
type TextInput interface {
	// Start gives the field text, selects anchor..caret, and shows the
	// keyboard; kind is "text", "password" or "area".
	Start(generation int64, text string, anchor, caret int64, kind string)
	// Select moves the selection without changing the text.
	Select(generation int64, anchor, caret int64)
	// Stop finishes composing, reports the field, reports TextAction
	// "stopped", and hides the keyboard unless a Start follows.
	Stop(generation int64)
}

// SetTextInput installs the activity's text field.
func SetTextInput(input TextInput) {
	if input == nil {
		host.SetTextPlatform(nil)
		return
	}
	host.SetTextPlatform(input)
}

// TextState reports the activity's text field: its text, its selection from
// anchor to caret, and its composing region (empty when nothing is being
// composed), in UTF-16 code units.
func TextState(generation int64, text string, anchor, caret, composeStart, composeEnd int) {
	host.TextState(generation, text, anchor, caret, composeStart, composeEnd)
}

// TextAction reports "enter", "tab", "backtab", "ended" (the user closed the
// keyboard) or "stopped" (a Stop is finished).
func TextAction(generation int64, action string) { host.TextAction(generation, action) }
`

// NewMobileWorkspace compiles nothing itself: it links an already compiled
// program for a phone and writes it as a library workspace. Only a program
// with a GUI Window or a Graphics Canvas can be a phone application, and it
// may use only the modules that run in-process.
//
// platform names the system in messages, such as "Android" or "iOS".
func NewMobileWorkspace(program *backend.GeneratedProgram, platform string) (*Workspace, []diagnostics.Diagnostic) {
	if program == nil {
		return nil, []diagnostics.Diagnostic{workspaceFailure("no program to build")}
	}
	if !program.RequiresGUI && !program.RequiresGraphics {
		return nil, []diagnostics.Diagnostic{{
			Code: backend.CodeInProcessUnsupported, Severity: diagnostics.SeverityError,
			Message: "an " + platform + " application needs a GUI Window or a Graphics Canvas; this program uses neither",
			Hint:    "open a Window with GUI.window or a Canvas with Graphics.open",
		}}
	}
	linked, failures := configureInProcess(program, Options{InProcess: true, InProcessGUI: true})
	if len(failures) != 0 {
		for index := range failures {
			failures[index].Message = strings.Replace(failures[index].Message, "--inprocess cannot build this program", "an "+platform+" application cannot use this program", 1)
			failures[index].Hint = strings.Replace(failures[index].Hint, "build without --inprocess; in this release", "in this release", 1)
		}
		return nil, failures
	}
	workspace, failures := NewWorkspace(linked)
	if len(failures) != 0 {
		return nil, failures
	}
	if err := workspace.toMobileLibrary(); err != nil {
		workspace.Close()
		return nil, []diagnostics.Diagnostic{workspaceFailure("could not prepare the mobile workspace: " + err.Error())}
	}
	return workspace, nil
}

// toMobileLibrary moves the root package into ahdapp and adds ahdmobile.
// The vendor tree is removed: the binding tool resolves its own packages
// (gobind's Java and Go glue) through the module system, against the pinned
// versions in go.mod and the checksums in go.sum.
func (workspace *Workspace) toMobileLibrary() error {
	root := workspace.Directory
	app := filepath.Join(root, MobileAppPackage)
	if err := os.Mkdir(app, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return err
		}
		text, ok := renamePackageMain(string(content), MobileAppPackage)
		if !ok {
			return &os.PathError{Op: "rename package", Path: name, Err: os.ErrInvalid}
		}
		if err := os.WriteFile(filepath.Join(app, name), []byte(text), 0o600); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(app, "ahdcode_mobile_start.go"), []byte(mobileStartSource), 0o600); err != nil {
		return err
	}
	entry := filepath.Join(root, MobileEntryPackage)
	if err := os.Mkdir(entry, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(entry, "ahdmobile.go"), []byte(mobileEntrySource), 0o600); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(root, "vendor")); err != nil {
		return err
	}
	workspace.vendored = false
	goMod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return err
	}
	// The in-process engine and Ebitengine's mobile packages need Go 1.26.
	text := strings.Replace(string(goMod), "\ngo 1.25\n", "\ngo 1.26.0\n", 1)
	return os.WriteFile(filepath.Join(root, "go.mod"), []byte(text), 0o600)
}

// renamePackageMain replaces the first package clause, which follows only
// comments and build constraints in generated files.
func renamePackageMain(text, name string) (string, bool) {
	switch {
	case strings.HasPrefix(text, "package main\n"):
		return "package " + name + "\n" + text[len("package main\n"):], true
	case strings.Contains(text, "\npackage main\n"):
		return strings.Replace(text, "\npackage main\n", "\npackage "+name+"\n", 1), true
	}
	return "", false
}

// GoCommand runs the workspace's Go toolchain in the workspace with extra
// environment, and returns its combined output. Module downloads go through
// the user's Go proxy settings and are checked against go.sum and the
// checksum database, as for any Go module.
func (workspace *Workspace) GoCommand(env []string, args ...string) (string, error) {
	command := exec.Command(workspace.toolchain, args...)
	command.Dir = workspace.Directory
	// Tools the command starts (the binding tool runs go itself) must find
	// the same toolchain first.
	path := filepath.Dir(workspace.toolchain) + string(os.PathListSeparator) + os.Getenv("PATH")
	command.Env = append(append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=-mod=mod", "PATH="+path), env...)
	if filepath.Base(filepath.Dir(filepath.Dir(workspace.toolchain))) == "go" {
		command.Env = append(command.Env, "GOROOT="+filepath.Dir(filepath.Dir(workspace.toolchain)))
	}
	output, err := command.CombinedOutput()
	return string(output), err
}

// GoToolchain is the go command the workspace builds with.
func (workspace *Workspace) GoToolchain() string { return workspace.toolchain }
