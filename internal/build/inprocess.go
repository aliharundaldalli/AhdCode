package build

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"

	backend "ahdcode/internal/backend/golang"
	"ahdcode/internal/diagnostics"
	"ahdcode/internal/sqliteengine"
	"ahdcode/internal/sqliteproto"
)

// Options selects how BuildProgramWith builds a program.
type Options struct {
	// InProcess links every helper-backed module the program uses into the
	// executable itself, so the program never starts an AhdCode helper
	// process. This is the runtime model of the mobile targets. Today only
	// SQLite (including persistent HTTP sessions) can run in-process; a
	// program that needs any other helper is rejected with BCK008 rather
	// than built into an application that would still start one.
	InProcess bool
}

// The in-process engine lives in two packages of the generated module, so
// none of its identifiers can meet the generated program's own.
const (
	inProcessProtoPath  = "ahdcodeprogram/ahdinprocess/sqliteproto"
	inProcessEnginePath = "ahdcodeprogram/ahdinprocess/sqliteengine"
)

// inProcessBlockers names the helper-backed modules a program uses that
// cannot yet run in-process, in a stable order.
func inProcessBlockers(program *backend.GeneratedProgram) []string {
	var blockers []string
	add := func(uses bool, module, helper string) {
		if uses {
			blockers = append(blockers, module+" (the "+helper+" helper)")
		}
	}
	add(program.RequiresGUI, "GUI", "ahdgui")
	add(program.RequiresGraphics, "Graphics", "ahdgraphics")
	add(program.RequiresPlot, "Plot", "ahdplot and ahdplotview")
	add(program.RequiresNumeric, "Numeric", "ahdnumeric")
	add(program.RequiresLatex, "Latex and PDF", "Tectonic")
	return blockers
}

// ConfigureInProcess rewrites a generated program for Options.InProcess:
// it links the SQLite engine, or reports BCK008 for a module that still
// needs a helper process. `ahdcode package --inprocess` uses it directly.
func ConfigureInProcess(program *backend.GeneratedProgram) (*backend.GeneratedProgram, []diagnostics.Diagnostic) {
	if program == nil {
		return program, nil
	}
	if blockers := inProcessBlockers(program); len(blockers) > 0 {
		return nil, []diagnostics.Diagnostic{{
			Code: backend.CodeInProcessUnsupported, Severity: diagnostics.SeverityError,
			Message: "--inprocess cannot build this program: " + strings.Join(blockers, ", ") + " still runs only in a helper process",
			Hint:    "build without --inprocess; in this release only SQLite (and persistent HTTP sessions) can run in-process",
		}}
	}
	if !program.RequiresSQLite {
		return program, nil
	}
	engine, err := sqliteengine.SourceForWorkspace(inProcessProtoPath)
	if err != nil {
		return nil, []diagnostics.Diagnostic{workspaceFailure(err.Error())}
	}
	copyProgram := *program
	copyProgram.LinksSQLiteEngine = true
	copyProgram.Files = append([]backend.GeneratedFile(nil), program.Files...)
	copyProgram.Files = append(copyProgram.Files,
		backend.GeneratedFile{Name: path.Join("ahdinprocess", "sqliteproto", "sqliteproto.go"), Content: sqliteproto.Source},
		backend.GeneratedFile{Name: path.Join("ahdinprocess", "sqliteengine", "engine.go"), Content: engine},
		backend.GeneratedFile{Name: "ahdcode_sqlite_inprocess.go", Content: fmt.Sprintf(
			"package main\n\nimport ahdsqliteengine %q\n\n// The SQLite engine is linked into this program; see ahdSQLiteInProcess.\nfunc init() { ahdSQLiteInProcess = ahdsqliteengine.Serve }\n", inProcessEnginePath)},
	)
	return &copyProgram, nil
}

// inProcessMinimumGoMinor is the oldest Go 1.x release that can build the
// linked SQLite engine: github.com/ncruces/go-sqlite3 declares go 1.26.0.
// Ordinary generated programs still need only Go 1.25.
const inProcessMinimumGoMinor = 26

// goMinorVersion parses `go env GOVERSION` output such as "go1.26.4" or
// "go1.27rc1". It reports false for anything else (a development build),
// which is then left to the go command itself.
func goMinorVersion(version string) (int, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(version), "go1.")
	if !ok {
		return 0, false
	}
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	minor, err := strconv.Atoi(rest[:end])
	return minor, err == nil
}

// checkInProcessToolchain explains an old toolchain before the build fails
// deep inside go build with a message that blames code generation.
func checkInProcessToolchain(toolchain string) []diagnostics.Diagnostic {
	command := exec.Command(toolchain, "env", "GOVERSION")
	command.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	output, err := command.Output()
	if err != nil {
		return nil
	}
	version := strings.TrimSpace(string(output))
	if minor, ok := goMinorVersion(version); ok && minor < inProcessMinimumGoMinor {
		return []diagnostics.Diagnostic{{
			Code: backend.CodeMissingToolchain, Severity: diagnostics.SeverityError,
			Message: fmt.Sprintf("--inprocess needs Go 1.%d or later to link the SQLite engine; the Go toolchain at %s is %s", inProcessMinimumGoMinor, toolchain, version),
			Hint:    "install a newer Go, or build without --inprocess (ordinary programs need Go 1.25 or later)",
		}}
	}
	return nil
}
