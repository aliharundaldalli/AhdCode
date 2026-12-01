package build

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"ahdcode/internal/backend/golang/ahdruntime/guivendor"
)

// The v3.0 Phase 1 window matrix: each scripted GUI or Graphics program runs
// against the helper processes and with the helpers' cores and window drivers
// linked in-process, and both must print the program's independent expected
// output (and save identical files). The in-process run points the helper
// overrides at files that do not exist, so it cannot start a helper.

var inProcessGUIOptions = Options{InProcess: true, InProcessGUI: true}

func buildWindowProgramIn(t *testing.T, inProcess bool, source string) string {
	t.Helper()
	directory := writeSources(t, map[string]string{"main.ahd": source})
	options := Options{}
	if inProcess {
		options = inProcessGUIOptions
		t.Setenv("AHDCODE_GUI_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdgui"))
		t.Setenv("AHDCODE_GRAPHICS_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdgraphics"))
	}
	executable, result := BuildProgramWith(filepath.Join(directory, "main.ahd"), filepath.Join(t.TempDir(), "program"), options)
	if result.HasErrors() {
		t.Fatalf("compilation failed:\n%s", diagnosticText(result.Diagnostics))
	}
	return executable
}

var windowModes = []struct {
	name      string
	inProcess bool
}{{"helper", false}, {"inprocess", true}}

func TestGUIHelperAndInProcessModesAgree(t *testing.T) {
	cases := []struct {
		name, program, script, dialogs, expected string
		// unixPaths marks a script whose dialog answers are Unix paths,
		// which are not absolute on Windows; there both modes must still
		// behave identically.
		unixPaths bool
	}{
		{"form", guiFormProgram, guiFormScript, "", guiFormExpected, false},
		{"edit", guiEditProgram, guiEditScript, "", guiEditExpected, false},
		{"style", guiStyleProgram, guiStyleScript, "", guiStyleExpected, false},
		{"widgets and dialogs", guiWidgetsProgram, guiWidgetsScript, guiWidgetsDialogs, guiWidgetsExpected, true},
	}
	for _, testCase := range cases {
		observed := map[string]string{}
		for _, mode := range windowModes {
			t.Run(testCase.name+"/"+mode.name, func(t *testing.T) {
				useHeadlessGUI(t, testCase.script)
				t.Setenv("AHDCODE_GUI_HEADLESS_DIALOGS", testCase.dialogs)
				executable := buildWindowProgramIn(t, mode.inProcess, testCase.program)
				stdout, stderr, code := runIn(t, executable, t.TempDir())
				observed[mode.name] = fmt.Sprintf("exit %d\nstdout %q\nstderr %q", code, stdout, stderr)
				if testCase.unixPaths && runtime.GOOS == "windows" {
					return
				}
				if code != 0 || stdout != testCase.expected {
					t.Fatalf("exit %d stderr %q\n have %q\n want %q", code, stderr, stdout, testCase.expected)
				}
			})
		}
		if observed["helper"] == "" || observed["helper"] != observed["inprocess"] {
			t.Fatalf("%s: the modes differ\nhelper:\n%s\ninprocess:\n%s", testCase.name, observed["helper"], observed["inprocess"])
		}
	}
}

// Every Graphics operation, the Turtle, errors and the lifecycle print the
// same text, and the saved PNG and SVG are byte-identical, in both modes.
func TestGraphicsHelperAndInProcessModesAgree(t *testing.T) {
	saved := map[string][]byte{}
	for _, mode := range windowModes {
		t.Run(mode.name, func(t *testing.T) {
			useHeadlessGraphics(t)
			directory := t.TempDir()
			executable := buildWindowProgramIn(t, mode.inProcess, graphicsSource(directory))
			stdout, stderr, code := runIn(t, executable, t.TempDir())
			if code != 0 || stdout != graphicsExpectedStdout {
				t.Fatalf("exit %d stderr %q\n have %q\n want %q", code, stderr, stdout, graphicsExpectedStdout)
			}
			for _, name := range []string{"parity.png", "parity.svg"} {
				content, err := os.ReadFile(filepath.Join(directory, name))
				if err != nil {
					t.Fatal(err)
				}
				saved[mode.name+"/"+name] = content
			}
		})
	}
	for _, name := range []string{"parity.png", "parity.svg"} {
		if len(saved["helper/"+name]) == 0 || !bytes.Equal(saved["helper/"+name], saved["inprocess/"+name]) {
			t.Fatalf("%s differs between the helper and in-process", name)
		}
	}
	for _, mode := range windowModes {
		t.Run("turtle events/"+mode.name, func(t *testing.T) {
			useHeadlessGraphics(t)
			t.Setenv("AHDCODE_GRAPHICS_HEADLESS_EVENTS", turtleEventScript)
			executable := buildWindowProgramIn(t, mode.inProcess, turtleEventProgram)
			stdout, stderr, code := runIn(t, executable, t.TempDir())
			if code != 0 || stdout != turtleEventExpected {
				t.Fatalf("exit %d stderr %q\n have %q\n want %q", code, stderr, stdout, turtleEventExpected)
			}
		})
	}
}

// Several Windows and a Canvas stay independent sessions in both modes.
func TestInProcessKeepsSeveralWindowsIndependent(t *testing.T) {
	program := `bring GUI
bring Graphics
from GUI bring (Window, Container, TextInput)
from Graphics bring Canvas
first: Window := GUI.window(title: "First")
firstForm: Container := first.column()
firstName: TextInput := firstForm.textInput()
second: Window := GUI.window(title: "Second")
secondForm: Container := second.column()
secondName: TextInput := secondForm.textInput()
canvas: Canvas := Graphics.open(width: 100, height: 80, title: "Drawing", background: "white")
canvas.circle(0, 0, 10)
firstName.setText("one")
secondName.setText("two")
write("{first.isOpen()} {second.isOpen()} {canvas.isOpen()} {firstName.text()} {secondName.text()}")
second.close()
write("{first.isOpen()} {second.isOpen()} {firstName.text()}")
canvas.close()
first.close()
write("{first.isOpen()} {canvas.isOpen()}")
`
	want := "true true true one two\ntrue false one\nfalse false\n"
	for _, mode := range windowModes {
		t.Run(mode.name, func(t *testing.T) {
			useHeadlessGUI(t, "[]")
			useHeadlessGraphics(t)
			executable := buildWindowProgramIn(t, mode.inProcess, program)
			stdout, stderr, code := runIn(t, executable, t.TempDir())
			if code != 0 || stdout != want {
				t.Fatalf("exit %d stderr %q\n have %q\n want %q", code, stderr, stdout, want)
			}
		})
	}
}

// Without a display a real Window and a real Canvas fail the same way in
// both modes: a catchable error naming the cause, never a hang or a crash.
func TestNoDisplayFailsTheSameWayInBothModes(t *testing.T) {
	program := `bring GUI
bring Graphics
from GUI bring (Window, GUIError)
from Graphics bring (Canvas, GraphicsError)
attempt {
    window: Local Window := GUI.window(title: "x")
    write("window opened")
} except GUIError as error {
    write("GUIError: " + error.message)
}
attempt {
    canvas: Local Canvas := Graphics.open(width: 50, height: 50, title: "y", background: "white")
    write("canvas opened")
} except GraphicsError as error {
    write("GraphicsError: " + error.message)
}
write("done")
`
	if runtime.GOOS != "linux" {
		t.Skip("only Linux can be made to have no display; macOS and Windows always have one")
	}
	outputs := map[string]string{}
	for _, mode := range windowModes {
		t.Run(mode.name, func(t *testing.T) {
			useHeadlessGUI(t, "[]")
			useHeadlessGraphics(t)
			for _, name := range []string{"AHDCODE_GUI_HEADLESS", "AHDCODE_GRAPHICS_HEADLESS", "DISPLAY", "WAYLAND_DISPLAY"} {
				t.Setenv(name, "")
			}
			executable := buildWindowProgramIn(t, mode.inProcess, program)
			stdout, stderr, code := runIn(t, executable, t.TempDir())
			if code != 0 || !strings.HasSuffix(stdout, "done\n") || strings.Contains(stdout, "opened") {
				t.Fatalf("exit %d stdout %q stderr %q", code, stdout, stderr)
			}
			outputs[mode.name] = stdout
		})
	}
	if outputs["helper"] != outputs["inprocess"] {
		t.Fatalf("modes differ without a display:\n helper    %q\n inprocess %q", outputs["helper"], outputs["inprocess"])
	}
}

// The embedded helpers are byte-for-byte cmd/ahdgui and cmd/ahdgraphics
// (core and window driver files, by the lists in each serve.go), the host and
// AhdCode's identity package, at the versions cmd/ahdgui resolves. Re-run
// tooling/inprocess/sync_gui_archive.py after changing any of them.
func TestGUIArchiveMatchesTheHelpers(t *testing.T) {
	root := filepath.Join("..", "..", "cmd")
	compare := func(prefix, directory string, keep func(name string) bool) {
		t.Helper()
		archived, err := guivendor.Under(prefix)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(directory)
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, entry := range entries {
			if !entry.IsDir() && keep(entry.Name()) {
				want = append(want, entry.Name())
			}
		}
		var have []string
		for name := range archived {
			have = append(have, name)
		}
		sort.Strings(want)
		sort.Strings(have)
		if strings.Join(have, " ") != strings.Join(want, " ") {
			t.Fatalf("%s differs from %s; run tooling/inprocess/sync_gui_archive.py\n have %v\n want %v", prefix, directory, have, want)
		}
		for _, name := range want {
			source, err := os.ReadFile(filepath.Join(directory, name))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(source, archived[name]) {
				t.Fatalf("archived %s%s differs from %s; run tooling/inprocess/sync_gui_archive.py", prefix, name, filepath.Join(directory, name))
			}
		}
	}
	for _, helper := range []struct{ archived, directory string }{{"gui", "ahdgui"}, {"graphics", "ahdgraphics"}} {
		directory := filepath.Join(root, helper.directory)
		serve, err := os.ReadFile(filepath.Join(directory, "serve.go"))
		if err != nil {
			t.Fatal(err)
		}
		list := func(heading string) map[string]bool {
			match := regexp.MustCompile(`(?s)` + heading + `.*?:\n//\n//\t(.*?)\n`).FindSubmatch(serve)
			if match == nil {
				t.Fatalf("%s/serve.go does not list its %s", helper.directory, heading)
			}
			names := map[string]bool{}
			for _, name := range strings.Split(string(match[1]), ",") {
				names[strings.TrimSpace(name)] = true
			}
			return names
		}
		window, process := list("Window driver files"), list("Process files")
		source := func(name string) bool { return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") }
		compare(helper.archived+"/core/", directory, func(name string) bool { return source(name) && !window[name] && !process[name] })
		compare(helper.archived+"/window/", directory, func(name string) bool { return source(name) && window[name] })
	}
	compare("host/", filepath.Join(root, "ahdgui", "host"), func(name string) bool { return !strings.HasSuffix(name, "_test.go") })
	compare("identity/", filepath.Join(root, "ahdidentity"), func(name string) bool {
		return (strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")) || strings.HasSuffix(name, ".png")
	})
	goMod, _ := os.ReadFile(filepath.Join(root, "ahdgui", "go.mod"))
	goSum, _ := os.ReadFile(filepath.Join(root, "ahdgui", "go.sum"))
	for _, requirement := range guivendor.Requires {
		pinned := strings.TrimSuffix(requirement, " // indirect")
		if !strings.Contains(string(goMod), "\t"+pinned+"\n") && !strings.Contains(string(goMod), "\t"+pinned+" // indirect\n") {
			t.Fatalf("cmd/ahdgui/go.mod does not pin %q", pinned)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(guivendor.GoSum), "\n") {
		if !strings.Contains(string(goSum), line+"\n") {
			t.Fatalf("cmd/ahdgui/go.sum lacks %q", line)
		}
	}
}

// The GUI and Graphics helpers name keys identically.
func TestGraphicsAndGUIKeyNamesAgree(t *testing.T) {
	gui, _ := os.ReadFile(filepath.Join("..", "..", "cmd", "ahdgui", "keynames.go"))
	graphics, _ := os.ReadFile(filepath.Join("..", "..", "cmd", "ahdgraphics", "keynames.go"))
	body := func(source []byte) string {
		text := string(source)
		return text[strings.Index(text, "var keyNameList"):]
	}
	if len(gui) == 0 || body(gui) != body(graphics) {
		t.Fatal("cmd/ahdgui and cmd/ahdgraphics list different key names")
	}
}

// buildRaceProgram builds source in-process with the Go race detector, so
// the generated runtime, the GUI core and the SQLite engine run their real
// goroutines under -race inside one program.
func buildRaceProgram(t *testing.T, source string) string {
	t.Helper()
	toolchain, err := FindGoToolchain()
	if err != nil {
		t.Skip(err)
	}
	cgo, _ := exec.Command(toolchain, "env", "CGO_ENABLED").Output()
	if strings.TrimSpace(string(cgo)) != "1" {
		t.Skip("the race detector needs cgo")
	}
	directory := writeSources(t, map[string]string{"main.ahd": source})
	result := Compile(filepath.Join(directory, "main.ahd"))
	if result.HasErrors() {
		t.Fatalf("compilation failed:\n%s", diagnosticText(result.Diagnostics))
	}
	program, failures := configureInProcess(result.Program, inProcessGUIOptions)
	if len(failures) != 0 {
		t.Fatalf("configure: %s", diagnosticText(failures))
	}
	workspace, failures := NewWorkspace(program)
	if len(failures) != 0 {
		t.Fatalf("workspace: %s", diagnosticText(failures))
	}
	defer workspace.Close()
	output := ExecutablePath(filepath.Join(t.TempDir(), "race-program"))
	command := exec.Command(toolchain, "build", "-race", "-mod=vendor", "-o", output, ".")
	command.Dir = workspace.Directory
	command.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=-mod=vendor", "GOPROXY=off")
	if text, err := command.CombinedOutput(); err != nil {
		t.Fatalf("race build failed: %v\n%s", err, text)
	}
	return output
}

// GUI callbacks write to an in-process SQLite database while two Windows and
// a Canvas with its own timer are open; the race detector must stay silent
// (it exits 66 when it is not).
func TestInProcessGUIAndSQLiteUnderTheRaceDetector(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the generated program with -race")
	}
	executable := buildRaceProgram(t, `bring GUI
bring SQLite
bring Graphics
from GUI bring (Window, Container, TextInput, Button)
from SQLite bring Database
from Graphics bring Canvas
db: Database := SQLite.open("notes.db")
canvas: Canvas := Graphics.open(width: 120, height: 90, title: "Sketch", background: "white")
canvas.every(5, lambda [@canvas] () -> canvas.circle(0, 0, 5))
db.execute("CREATE TABLE IF NOT EXISTS notes (body TEXT NOT NULL)")
other: Window := GUI.window(title: "Other")
otherForm: Container := other.column()
otherForm.label("second window")
window: Window := GUI.window(title: "Notes")
form: Container := window.column()
note: TextInput := form.textInput()
save: Button := form.button("Save")
saveNote: Function := () -> Nothing uses [@note, @db] {
    db.begin()
    db.execute("INSERT INTO notes VALUES (?)", [SQLite.fromString(note.text())])
    db.commit()
}
save.onClick(saveNote)
window.every(5, lambda () -> write(""))
window.wait()
other.close()
canvas.close()
write("saved {db.query("SELECT COUNT(*) AS n FROM notes")[0]["n"].int()}")
db.close()
`)
	useHeadlessGUI(t, `[{"event":"type","widget":2,"text":"bir"},{"event":"click","widget":3},{"event":"type","widget":2,"text":" iki"},{"event":"click","widget":3}]`)
	useHeadlessGraphics(t)
	t.Setenv("AHDCODE_GUI_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdgui"))
	t.Setenv("AHDCODE_GRAPHICS_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdgraphics"))
	t.Setenv("AHDCODE_SQLITE_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdsqlite"))
	stdout, stderr, code := runIn(t, executable, t.TempDir())
	if code != 0 || strings.Contains(stderr, "DATA RACE") || !strings.HasSuffix(stdout, "saved 2\n") {
		t.Fatalf("exit %d\nstdout %q\nstderr:\n%s", code, stdout, stderr)
	}
}

// The in-process window driver, host and helper cores compile for every
// desktop target without cgo, as the helpers do. (Each OS's CI job also runs
// the headless matrix natively; Linux CI also opens real windows under Xvfb.)
func TestInProcessWindowingCompilesForDesktopTargets(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles the generated workspace")
	}
	directory := writeSources(t, map[string]string{"main.ahd": realWindowRaceSource})
	result := Compile(filepath.Join(directory, "main.ahd"))
	if result.HasErrors() {
		t.Fatalf("compilation failed:\n%s", diagnosticText(result.Diagnostics))
	}
	program, failures := configureInProcess(result.Program, inProcessGUIOptions)
	if len(failures) != 0 {
		t.Fatalf("configure: %s", diagnosticText(failures))
	}
	workspace, failures := NewWorkspace(program)
	if len(failures) != 0 {
		t.Fatalf("workspace: %s", diagnosticText(failures))
	}
	defer workspace.Close()
	for _, target := range []Target{{OS: "windows", Arch: "amd64"}, {OS: "darwin", Arch: "arm64"}, {OS: "linux", Arch: "arm64"}} {
		output := filepath.Join(t.TempDir(), "program-"+target.OS+"-"+target.Arch)
		if failures := workspace.buildFor(output, target, nil); len(failures) != 0 {
			t.Fatalf("%s/%s build failed:\n%s", target.OS, target.Arch, diagnosticText(failures))
		}
	}
}

// The helpers' cores are engine-free: only window driver files may import
// Ebitengine, so another platform driver can replace them.
func TestGUIArchiveCoresAreEngineFree(t *testing.T) {
	for _, core := range []string{"gui/core/", "graphics/core/"} {
		files, err := guivendor.Under(core)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Fatalf("no files under %s", core)
		}
		for name, source := range files {
			if strings.Contains(string(source), "github.com/hajimehoshi/ebiten") {
				t.Errorf("%s%s imports Ebitengine; list it among its helper's window driver files in serve.go", core, name)
			}
		}
	}
}
