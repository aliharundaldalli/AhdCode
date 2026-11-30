package build

import (
	"fmt"
	"path"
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
