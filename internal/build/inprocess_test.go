package build

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	backend "ahdcode/internal/backend/golang"
)

// The v3.0 Phase 1 regression matrix: every program here runs once against
// the ahdsqlite helper process and once with the engine linked in-process,
// and both modes must print the same thing. The in-process run happens with
// AHDCODE_SQLITE_RUNTIME pointing at a file that does not exist, so it can
// only pass if the program never looks for a helper.

type sqliteMode struct {
	name    string
	options Options
}

var sqliteModes = []sqliteMode{{"helper", Options{}}, {"inprocess", Options{InProcess: true}}}

func buildSQLiteProgramIn(t *testing.T, mode sqliteMode, source string) string {
	t.Helper()
	directory := writeSources(t, map[string]string{"main.ahd": source})
	if mode.options.InProcess {
		t.Setenv("AHDCODE_SQLITE_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdsqlite"))
	} else {
		sqliteHelperForTest(t)
	}
	path, result := BuildProgramWith(filepath.Join(directory, "main.ahd"), filepath.Join(t.TempDir(), "program"), mode.options)
	if result.HasErrors() {
		t.Fatalf("%s compilation failed:\n%s", mode.name, diagnosticText(result.Diagnostics))
	}
	return path
}

// sqliteParityProgram covers handles, every value kind, transactions,
// catchable errors, :memory:, a file database, options and backup.
const sqliteParityProgram = `bring SQLite
from SQLite bring (Database, SQLiteError, SQLiteValue)

memory: Database := SQLite.open(":memory:")
memory.execute("CREATE TABLE v (id INTEGER PRIMARY KEY, t TEXT, r REAL, n TEXT)")
memory.execute("INSERT INTO v VALUES (?, ?, ?, ?)", [SQLite.fromInt(-7), SQLite.fromString("Çağrı ☕ 😀"), SQLite.fromReal(2.5), SQLite.nullValue()])
row: Pair<String, SQLiteValue> := memory.query("SELECT id, t, r, n FROM v")[0]
write("{row["id"].int()} {row["t"].string()} {row["r"].real()} {row["n"].kind()} {memory.lastInsertId()}")

memory.begin()
memory.execute("INSERT INTO v (id) VALUES (1)")
memory.rollback()
memory.begin()
memory.execute("INSERT INTO v (id) VALUES (2)")
memory.commit()
write(memory.query("SELECT COUNT(*) AS n FROM v")[0]["n"].int())

attempt {
    memory.execute("SELEC 1")
    write("syntax: ok")
} except SQLiteError as error {
    write("syntax: SQLiteError " + error.message)
}
attempt {
    memory.execute("INSERT INTO v (id) VALUES (2)")
    write("unique: ok")
} except SQLiteError as error {
    write("unique: SQLiteError " + error.message)
}
attempt {
    memory.query("SELECT * FROM ghosts")
    write("missing: ok")
} except SQLiteError as error {
    write("missing: SQLiteError " + error.message)
}
attempt {
    memory.execute("INSERT INTO v (id) VALUES (?)", [])
    write("placeholders: ok")
} except SQLiteError as error {
    write("placeholders: SQLiteError " + error.message)
}
memory.close()
attempt {
    memory.query("SELECT 1")
    write("closed: ok")
} except SQLiteError as error {
    write("closed: SQLiteError " + error.message)
}

file: Database := SQLite.openWithOptions("app.db", false, 1500)
file.execute("PRAGMA journal_mode=WAL")
file.execute("CREATE TABLE notes (body TEXT NOT NULL)")
file.execute("INSERT INTO notes VALUES (?)", [SQLite.fromString("kept")])
file.backupTo("copy.db")
file.close()
copy: Database := SQLite.openWithOptions("copy.db", true, 0)
write(copy.query("SELECT body FROM notes")[0]["body"].string())
attempt {
    copy.execute("INSERT INTO notes VALUES ('x')")
    write("readonly: ok")
} except SQLiteError as error {
    write("readonly: SQLiteError " + error.message)
}
copy.close()
`

const sqliteParityExpected = "-7 Çağrı ☕ 😀 2.5 Null -7\n" +
	"2\n" +
	"syntax: SQLiteError near \"SELEC\": syntax error\n" +
	"unique: SQLiteError UNIQUE constraint failed: v.id\n" +
	"missing: SQLiteError no such table: ghosts\n" +
	"placeholders: SQLiteError the SQL statement has 1 parameter placeholder(s); received 0 value(s)\n" +
	"closed: SQLiteError the Database is closed\n" +
	"kept\n" +
	"readonly: SQLiteError attempt to write a readonly database\n"

func TestSQLiteHelperAndInProcessModesAgree(t *testing.T) {
	outputs := map[string]string{}
	for _, mode := range sqliteModes {
		t.Run(mode.name, func(t *testing.T) {
			executable := buildSQLiteProgramIn(t, mode, sqliteParityProgram)
			directory := t.TempDir()
			stdout, stderr, code := runIn(t, executable, directory)
			if code != 0 || stderr != "" {
				t.Fatalf("exit %d stderr %q stdout %q", code, stderr, stdout)
			}
			outputs[mode.name] = stdout
		})
	}
	if outputs["helper"] == "" || outputs["helper"] != outputs["inprocess"] {
		t.Fatalf("modes differ:\n helper    %q\n inprocess %q", outputs["helper"], outputs["inprocess"])
	}
	// Equal modes are not enough: both must also be right. Each line is the
	// value SQLite itself defines (rowid -7, one rolled-back and one
	// committed insert, SQLite's own error texts).
	if outputs["helper"] != sqliteParityExpected {
		t.Fatalf("output\n have %q\n want %q", outputs["helper"], sqliteParityExpected)
	}
}

func TestSQLiteAcceptanceProgramInBothModes(t *testing.T) {
	for _, mode := range sqliteModes {
		t.Run(mode.name, func(t *testing.T) {
			executable := buildSQLiteProgramIn(t, mode, sqliteStudentsProgram)
			directory := t.TempDir()
			out, errorOutput, code := runIn(t, executable, directory)
			if want := "1 Ayşe 91.5\n2 Deniz 78.0\n1\n2\n1\n"; code != 0 || out != want {
				t.Fatalf("exit %d stdout %q want %q stderr %s", code, out, want, errorOutput)
			}
			// The second run fails on CREATE TABLE with the same clean report.
			out, errorOutput, code = runIn(t, executable, directory)
			if code == 0 || !strings.HasPrefix(errorOutput, "SQLiteError: ") || !strings.Contains(errorOutput, "table students already exists") || strings.Contains(errorOutput, "goroutine ") {
				t.Fatalf("second run: code %d stdout %q stderr %q", code, out, errorOutput)
			}
		})
	}
}

// An open transaction at program exit is rolled back, and the in-process
// engine has closed the database before the process ends: no rollback
// journal is left beside it.
func TestSQLiteInProcessClosesConnectionsAtExit(t *testing.T) {
	mode := sqliteModes[1]
	executable := buildSQLiteProgramIn(t, mode, `bring SQLite
from SQLite bring Database
db: Database := SQLite.open("exit.db")
db.execute("CREATE TABLE t (x INTEGER)")
db.execute("INSERT INTO t VALUES (1)")
db.begin()
db.execute("INSERT INTO t VALUES (2)")
write("leaving")
`)
	directory := t.TempDir()
	if out, errorOutput, code := runIn(t, executable, directory); code != 0 || out != "leaving\n" {
		t.Fatalf("exit %d stdout %q stderr %q", code, out, errorOutput)
	}
	if _, err := os.Stat(filepath.Join(directory, "exit.db-journal")); !os.IsNotExist(err) {
		t.Fatalf("the rollback journal is still present after exit: %v", err)
	}
	reader := buildSQLiteProgramIn(t, mode, `bring SQLite
from SQLite bring Database
db: Database := SQLite.open("exit.db")
write(db.query("SELECT COUNT(*) AS n FROM t")[0]["n"].int())
db.close()
`)
	if out, errorOutput, code := runIn(t, reader, directory); code != 0 || out != "1\n" {
		t.Fatalf("exit %d stdout %q stderr %q (the uncommitted row must be gone)", code, out, errorOutput)
	}
}

// The helper mode really depends on the helper: with the same missing
// helper path the ordinary build cannot open a Database. This is what makes
// the in-process runs above meaningful.
func TestSQLiteHelperModeNeedsTheHelper(t *testing.T) {
	directory := writeSources(t, map[string]string{"main.ahd": "bring SQLite\ndb := SQLite.open(\":memory:\")\ndb.close()\nwrite(\"opened\")\n"})
	t.Setenv("AHDCODE_SQLITE_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdsqlite"))
	executable, result := BuildProgram(filepath.Join(directory, "main.ahd"), filepath.Join(t.TempDir(), "program"))
	if result.HasErrors() {
		t.Fatalf("compilation failed:\n%s", diagnosticText(result.Diagnostics))
	}
	isolated := t.TempDir()
	copied := filepath.Join(isolated, filepath.Base(executable))
	content, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copied, content, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", isolated)
	if out, errorOutput, code := runIn(t, copied, isolated); code == 0 || !strings.Contains(errorOutput, "ahdsqlite") {
		t.Fatalf("expected a missing-helper SQLiteError, got exit %d stdout %q stderr %q", code, out, errorOutput)
	}
}

func TestInProcessRejectsHelperOnlyModules(t *testing.T) {
	for name, source := range map[string]string{
		"GUI":      "bring GUI\nfrom GUI bring Window\nwindow: Window := GUI.window(\"x\", 200, 100)\nwindow.close()\n",
		"Graphics": "bring Graphics\nfrom Graphics bring Canvas\ncanvas: Canvas := Graphics.open(width: 100, height: 100, title: \"x\", background: \"#ffffff\")\ncanvas.close()\n",
	} {
		t.Run(name, func(t *testing.T) {
			directory := writeSources(t, map[string]string{"main.ahd": source})
			_, result := BuildProgramWith(filepath.Join(directory, "main.ahd"), filepath.Join(t.TempDir(), "program"), Options{InProcess: true})
			var found bool
			for _, item := range result.Diagnostics {
				if item.Code == backend.CodeInProcessUnsupported && strings.Contains(item.Message, name+" (the ") {
					found = true
				}
			}
			if !found {
				t.Fatalf("want %s naming %s, got:\n%s", backend.CodeInProcessUnsupported, name, diagnosticText(result.Diagnostics))
			}
		})
	}
}

// A program that does not use SQLite builds the same way in both modes: no
// engine and no vendored tree join its workspace.
func TestInProcessLeavesPlainProgramsAlone(t *testing.T) {
	directory := writeSources(t, map[string]string{"main.ahd": "write(1)\n"})
	result := Compile(filepath.Join(directory, "main.ahd"))
	program, failures := ConfigureInProcess(result.Program)
	if len(failures) != 0 || program.LinksSQLiteEngine || len(program.Files) != len(result.Program.Files) {
		t.Fatalf("plain program changed: failures %v links %v", failures, program.LinksSQLiteEngine)
	}
}

// The in-process SQLite program is the first AhdCode program shape that needs
// no helper at all, so it is the first one that can target a phone. Android
// links an ordinary CGO-free executable. An iOS executable needs external
// (cgo) linking through Xcode's clang, which this check does not have, so
// for iOS every package except the main one is compiled for ios/arm64, and
// the main package (whose files only carry darwin build constraints, which
// ios satisfies) is linked for darwin/arm64. None of this proves the program
// runs on a device: that needs the Phase 2 application shell.
func TestInProcessSQLiteWorkspaceCompilesForMobileTargets(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compiles the generated workspace")
	}
	directory := writeSources(t, map[string]string{"main.ahd": sqliteStudentsProgram})
	result := Compile(filepath.Join(directory, "main.ahd"))
	if result.HasErrors() {
		t.Fatalf("compilation failed:\n%s", diagnosticText(result.Diagnostics))
	}
	program, failures := ConfigureInProcess(result.Program)
	if len(failures) != 0 {
		t.Fatalf("configure: %v", failures)
	}
	workspace, failures := NewWorkspace(program)
	if len(failures) != 0 {
		t.Fatalf("workspace: %v", failures)
	}
	defer workspace.Close()
	output := filepath.Join(t.TempDir(), "program-android-arm64")
	if failures := workspace.buildFor(output, Target{OS: "android", Arch: "arm64"}, nil); len(failures) != 0 {
		t.Fatalf("android/arm64 build failed:\n%s", diagnosticText(failures))
	}
	// CC=false makes runtime/cgo's C step fail loudly instead of finding
	// some unrelated host compiler; the main package depends on it.
	command := exec.Command(workspace.toolchain, "list", "-mod=vendor", "-export", "-deps", "-e",
		"-f", "{{.ImportPath}}={{if .Export}}compiled{{else}}missing{{end}}", ".")
	command.Dir = workspace.Directory
	command.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOOS=ios", "GOARCH=arm64", "CGO_ENABLED=1", "CC=false", "GOFLAGS=-mod=vendor", "GOPROXY=off")
	out, _ := command.Output()
	compiled := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		name, state, _ := strings.Cut(line, "=")
		if state != "compiled" && name != "runtime/cgo" && name != "unsafe" && name != "ahdcodeprogram" {
			t.Fatalf("ios/arm64: package %s did not compile:\n%s", name, out)
		}
		compiled[name] = state == "compiled"
	}
	for _, name := range []string{inProcessEnginePath, inProcessProtoPath, "github.com/ncruces/go-sqlite3", "github.com/ncruces/go-sqlite3-wasm/v5"} {
		if !compiled[name] {
			t.Fatalf("ios/arm64: %s was not compiled:\n%s", name, out)
		}
	}
	darwin := filepath.Join(t.TempDir(), "program-darwin-arm64")
	if failures := workspace.buildFor(darwin, Target{OS: "darwin", Arch: "arm64"}, nil); len(failures) != 0 {
		t.Fatalf("darwin/arm64 build failed:\n%s", diagnosticText(failures))
	}
}

func TestGoMinorVersionParsing(t *testing.T) {
	for text, want := range map[string]int{"go1.26.4": 26, "go1.25.5\n": 25, "go1.27rc1": 27, "go1.26": 26} {
		if got, ok := goMinorVersion(text); !ok || got != want {
			t.Fatalf("goMinorVersion(%q) = %d %v, want %d", text, got, ok, want)
		}
	}
	for _, text := range []string{"devel go1.27-abc", "", "go2.0"} {
		if _, ok := goMinorVersion(text); ok {
			t.Fatalf("goMinorVersion(%q) should not parse", text)
		}
	}
}

// An older Go gets a toolchain diagnostic naming the requirement, not a go
// build failure that calls itself a code-generation defect. The fake go
// answers only `go env GOVERSION`.
func TestInProcessExplainsAnOldGoToolchain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script stand-in for the go command")
	}
	fake := filepath.Join(t.TempDir(), "go")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho go1.25.5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	failures := checkInProcessToolchain(fake)
	if len(failures) != 1 || failures[0].Code != backend.CodeMissingToolchain || !strings.Contains(failures[0].Message, "Go 1.26 or later") || !strings.Contains(failures[0].Message, "go1.25.5") {
		t.Fatalf("diagnostics %+v", failures)
	}
	current, err := FindGoToolchain()
	if err != nil {
		t.Fatal(err)
	}
	if failures := checkInProcessToolchain(current); len(failures) != 0 {
		t.Fatalf("the toolchain running these tests was rejected: %+v", failures)
	}
}
