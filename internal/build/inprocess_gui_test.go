package build

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"ahdcode/internal/backend/golang/ahdruntime/guivendor"
)

// The v3.0 Phase 1 GUI matrix: each scripted GUI program runs against the
// ahdgui helper process and with the helper's core linked in-process, and
// both must print the program's independent expected output. The in-process
// run points AHDCODE_GUI_RUNTIME at a file that does not exist.

var inProcessGUIOptions = Options{InProcess: true, InProcessHeadlessGUI: true}

func buildGUIProgramIn(t *testing.T, inProcess bool, source string) string {
	t.Helper()
	directory := writeSources(t, map[string]string{"main.ahd": source})
	options := Options{}
	if inProcess {
		options = inProcessGUIOptions
		t.Setenv("AHDCODE_GUI_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdgui"))
	}
	executable, result := BuildProgramWith(filepath.Join(directory, "main.ahd"), filepath.Join(t.TempDir(), "program"), options)
	if result.HasErrors() {
		t.Fatalf("compilation failed:\n%s", diagnosticText(result.Diagnostics))
	}
	return executable
}

func TestGUIHelperAndInProcessModesAgree(t *testing.T) {
	cases := []struct {
		name, program, script, dialogs, expected string
	}{
		{"form", guiFormProgram, guiFormScript, "", guiFormExpected},
		{"edit", guiEditProgram, guiEditScript, "", guiEditExpected},
		{"style", guiStyleProgram, guiStyleScript, "", guiStyleExpected},
		{"widgets and dialogs", guiWidgetsProgram, guiWidgetsScript, guiWidgetsDialogs, guiWidgetsExpected},
	}
	for _, testCase := range cases {
		for _, inProcess := range []bool{false, true} {
			mode := map[bool]string{false: "helper", true: "inprocess"}[inProcess]
			t.Run(testCase.name+"/"+mode, func(t *testing.T) {
				useHeadlessGUI(t, testCase.script)
				t.Setenv("AHDCODE_GUI_HEADLESS_DIALOGS", testCase.dialogs)
				executable := buildGUIProgramIn(t, inProcess, testCase.program)
				stdout, stderr, code := runIn(t, executable, t.TempDir())
				if code != 0 || stdout != testCase.expected {
					t.Fatalf("exit %d stderr %q\n have %q\n want %q", code, stderr, stdout, testCase.expected)
				}
			})
		}
	}
}

// Several Windows at once stay several independent sessions in-process,
// exactly as several helper processes: the desktop contract is unchanged.
func TestInProcessGUIKeepsSeveralWindows(t *testing.T) {
	program := `bring GUI
from GUI bring (Window, Container, TextInput)
first: Window := GUI.window(title: "First")
firstForm: Container := first.column()
firstName: TextInput := firstForm.textInput()
second: Window := GUI.window(title: "Second")
secondForm: Container := second.column()
secondName: TextInput := secondForm.textInput()
firstName.setText("one")
secondName.setText("two")
write("{first.isOpen()} {second.isOpen()} {firstName.text()} {secondName.text()}")
second.close()
write("{first.isOpen()} {second.isOpen()} {firstName.text()}")
first.close()
write("{first.isOpen()}")
`
	want := "true true one two\ntrue false one\nfalse\n"
	for _, inProcess := range []bool{false, true} {
		useHeadlessGUI(t, "[]")
		executable := buildGUIProgramIn(t, inProcess, program)
		stdout, stderr, code := runIn(t, executable, t.TempDir())
		if code != 0 || stdout != want {
			t.Fatalf("inprocess=%v exit %d stderr %q\n have %q\n want %q", inProcess, code, stderr, stdout, want)
		}
	}
}

// Without a window driver a real Window must fail loudly with the reason,
// never pretend to open.
func TestInProcessGUIRefusesARealWindow(t *testing.T) {
	useHeadlessGUI(t, "[]")
	t.Setenv("AHDCODE_GUI_HEADLESS", "")
	executable := buildGUIProgramIn(t, true, "bring GUI\nwindow := GUI.window(title: \"x\")\nwrite(\"opened\")\n")
	stdout, stderr, code := runIn(t, executable, t.TempDir())
	if code == 0 || stdout != "" || !strings.HasPrefix(stderr, "GUIError: ") || !strings.Contains(stderr, "no window driver yet") {
		t.Fatalf("exit %d stdout %q stderr %q", code, stdout, stderr)
	}
}

// The embedded core is byte-for-byte cmd/ahdgui's core, and it pins the
// versions cmd/ahdgui resolves. Re-run tooling/inprocess/sync_gui_core.py
// after changing the helper.
func TestGUICoreArchiveMatchesTheHelper(t *testing.T) {
	helper := filepath.Join("..", "..", "cmd", "ahdgui")
	serve, err := os.ReadFile(filepath.Join(helper, "serve.go"))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?s)are the only files that import the window library:\n//\n(.*?)\n//\n`).FindSubmatch(serve)
	if match == nil {
		t.Fatal("cmd/ahdgui/serve.go no longer lists its driver files")
	}
	drivers := map[string]bool{}
	for _, name := range regexp.MustCompile(`[a-z_]+\.go`).FindAll(match[1], -1) {
		drivers[string(name)] = true
	}
	entries, err := os.ReadDir(helper)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && !drivers[name] {
			want = append(want, name)
		}
	}
	core, err := guivendor.Core()
	if err != nil {
		t.Fatal(err)
	}
	var have []string
	for name := range core {
		have = append(have, name)
	}
	sort.Strings(want)
	sort.Strings(have)
	if strings.Join(have, " ") != strings.Join(want, " ") {
		t.Fatalf("archived core files differ from the helper; run tooling/inprocess/sync_gui_core.py\n have %v\n want %v", have, want)
	}
	for _, name := range want {
		source, err := os.ReadFile(filepath.Join(helper, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(source, core[name]) {
			t.Fatalf("archived %s differs from cmd/ahdgui/%s; run tooling/inprocess/sync_gui_core.py", name, name)
		}
	}
	goMod, _ := os.ReadFile(filepath.Join(helper, "go.mod"))
	goSum, _ := os.ReadFile(filepath.Join(helper, "go.sum"))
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

// GUI callbacks write to an in-process SQLite database while two Windows are
// open; the race detector must stay silent (it exits 66 when it is not).
func TestInProcessGUIAndSQLiteUnderTheRaceDetector(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the generated program with -race")
	}
	executable := buildRaceProgram(t, `bring GUI
bring SQLite
from GUI bring (Window, Container, TextInput, Button)
from SQLite bring Database
db: Database := SQLite.open("notes.db")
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
write("saved {db.query("SELECT COUNT(*) AS n FROM notes")[0]["n"].int()}")
db.close()
`)
	useHeadlessGUI(t, `[{"event":"type","widget":2,"text":"bir"},{"event":"click","widget":3},{"event":"type","widget":2,"text":" iki"},{"event":"click","widget":3}]`)
	t.Setenv("AHDCODE_GUI_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdgui"))
	t.Setenv("AHDCODE_SQLITE_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdsqlite"))
	stdout, stderr, code := runIn(t, executable, t.TempDir())
	if code != 0 || strings.Contains(stderr, "DATA RACE") || !strings.HasSuffix(stdout, "saved 2\n") {
		t.Fatalf("exit %d\nstdout %q\nstderr:\n%s", code, stdout, stderr)
	}
}
