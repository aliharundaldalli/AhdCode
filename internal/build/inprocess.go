package build

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"

	backend "ahdcode/internal/backend/golang"
	"ahdcode/internal/backend/golang/ahdruntime/guivendor"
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
	// InProcessGUI (experimental, with InProcess) also links the ahdgui and
	// ahdgraphics helpers' cores and their Ebitengine window drivers. Every
	// Window, dialog and Canvas then runs as a session inside the program, and
	// all of them share one window loop on the main thread (cmd/ahdgui/host):
	// one OS window shows the newest open surface, as on a phone. It is not
	// offered on the command line while it is experimental.
	InProcessGUI bool
}

// The in-process engine lives in two packages of the generated module, so
// none of its identifiers can meet the generated program's own.
const (
	inProcessProtoPath    = "ahdcodeprogram/ahdinprocess/sqliteproto"
	inProcessEnginePath   = "ahdcodeprogram/ahdinprocess/sqliteengine"
	inProcessGUIPath      = "ahdcodeprogram/ahdinprocess/ahdgui"
	inProcessGraphicsPath = "ahdcodeprogram/ahdinprocess/ahdgraphics"
	inProcessHostPath     = "ahdcodeprogram/ahdinprocess/host"
	inProcessIdentityPath = "ahdcodeprogram/ahdinprocess/ahdidentity"
)

// inProcessBlockers names the helper-backed modules a program uses that
// cannot yet run in-process, in a stable order.
func inProcessBlockers(program *backend.GeneratedProgram, options Options) []string {
	var blockers []string
	add := func(uses bool, module, helper string) {
		if uses {
			blockers = append(blockers, module+" (the "+helper+" helper)")
		}
	}
	add(program.RequiresGUI && !options.InProcessGUI, "GUI", "ahdgui")
	add(program.RequiresGraphics && !options.InProcessGUI, "Graphics", "ahdgraphics")
	add(program.RequiresPlot, "Plot", "ahdplot and ahdplotview")
	add(program.RequiresNumeric, "Numeric", "ahdnumeric")
	add(program.RequiresLatex, "Latex and PDF", "Tectonic")
	return blockers
}

// ConfigureInProcess rewrites a generated program for Options.InProcess:
// it links the SQLite engine, or reports BCK008 for a module that still
// needs a helper process. `ahdcode package --inprocess` uses it directly.
func ConfigureInProcess(program *backend.GeneratedProgram) (*backend.GeneratedProgram, []diagnostics.Diagnostic) {
	return configureInProcess(program, Options{InProcess: true})
}

func configureInProcess(program *backend.GeneratedProgram, options Options) (*backend.GeneratedProgram, []diagnostics.Diagnostic) {
	if program == nil {
		return program, nil
	}
	if blockers := inProcessBlockers(program, options); len(blockers) > 0 {
		return nil, []diagnostics.Diagnostic{{
			Code: backend.CodeInProcessUnsupported, Severity: diagnostics.SeverityError,
			Message: "--inprocess cannot build this program: " + strings.Join(blockers, ", ") + " still runs only in a helper process",
			Hint:    "build without --inprocess; in this release only SQLite (and persistent HTTP sessions) can run in-process",
		}}
	}
	if (program.RequiresGUI || program.RequiresGraphics) && options.InProcessGUI {
		linked, failures := linkWindowing(program)
		if len(failures) != 0 {
			return nil, failures
		}
		program = linked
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

// guiDriver and graphicsDriver complete the helpers' packages in-process:
// the counterpart of each helper's process files (main.go, runGame, and for
// the GUI the system dialogs). Windows run on the shared host loop, and the
// GUI always uses its own drawn dialog (dialog_fallback.go).
const guiDriver = `package ahdgui

import (
	"io"

	"github.com/hajimehoshi/ebiten/v2"

	host "` + inProcessHostPath + `"
)

// runGame shows the window as a surface of the program's window loop and
// blocks until it is finished, as ebiten.RunGame does in the helper.
func runGame(w *window) error {
	return host.Run(w, func() {
		m := w.session.model
		m.mu.Lock()
		title, width, height := m.title, m.width, m.height
		m.mu.Unlock()
		ebiten.SetWindowTitle(title)
		ebiten.SetWindowSize(width, height)
		ebiten.SetTPS(30)
		// Update applies the title and resizing mode again when they differ.
		w.title = title
		w.resizable = !m.isResizable()
	})
}

// nativeDialog never handles a dialog in-process: system dialogs need the
// main thread the window loop owns, so the drawn dialog is used everywhere.
func nativeDialog(dialogRequest) (dialogResult, bool, error) { return dialogResult{}, false, nil }

// Lifecycle reports the application's pause or resume, which the platform
// sent to the window loop, to the program as this session's event.
func (w *window) Lifecycle(kind string) { w.session.emit(event{Event: kind}) }

// Serve runs one session over input and output, as the helper does over its
// standard streams, and returns the helper's exit code.
func Serve(input io.Reader, output io.Writer) int { return serveStreams(input, output) }
`

const graphicsDriver = `package ahdgraphics

import (
	"errors"
	"io"

	"github.com/hajimehoshi/ebiten/v2"

	host "` + inProcessHostPath + `"
)

// runGame shows the Canvas as a surface of the program's window loop and
// blocks until it is finished, as ebiten.RunGame does in the helper.
func runGame(w *window) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = errors.New("the window library stopped")
		}
	}()
	return host.Run(w, func() {
		m := w.session.model
		m.mu.Lock()
		title, width, height := m.title, m.width, m.height
		m.mu.Unlock()
		ebiten.SetWindowTitle(title)
		ebiten.SetWindowSize(width, height)
		ebiten.SetWindowResizingMode(ebiten.WindowResizingModeDisabled)
		ebiten.SetTPS(windowTPS)
	})
}

// Lifecycle reports the application's pause or resume, which the platform
// sent to the window loop, to the program as this session's event.
func (w *window) Lifecycle(kind string) { w.session.emit(event{Event: kind}) }

// Serve runs one session over input and output, as the helper does over its
// standard streams, and returns the helper's exit code.
func Serve(input io.Reader, output io.Writer) int { return serveStreams(input, output) }
`

// guiMobileDriver completes the in-process GUI on a phone, where every Window
// is a screen and fills the display, touches come from the activity's event
// queue, and a focused text field is edited through the activity's platform
// text field (the window loop's text queue). Desktop builds exclude it.
const guiMobileDriver = `//go:build android || ios

package ahdgui

import host "` + inProcessHostPath + `"

func init() {
	fillScreen = true
	touchEvents = host.NextTouch
	imeTrace = host.Tracef
	platformText = hostText{}
}

// hostText is the platform text field behind the window loop's queue.
type hostText struct{}

func (hostText) start(value string, anchor, caret int, kind string) int64 {
	return host.TextStart(value, anchor, caret, kind)
}
func (hostText) selectRange(anchor, caret int) int64 { return host.TextSelect(anchor, caret) }
func (hostText) stop(generation int64)              { host.TextStop(generation) }
func (hostText) active() int64                      { return host.TextActive() }
func (hostText) next() (textEvent, bool) {
	event, ok := host.NextText()
	return textEvent{generation: event.Generation, action: event.Action, text: event.Text,
		anchor: event.Anchor, caret: event.Caret, composeStart: event.ComposeStart, composeEnd: event.ComposeEnd}, ok
}
`

// graphicsMobileDriver gives a Canvas on a phone the same touch events.
const graphicsMobileDriver = `//go:build android || ios

package ahdgraphics

import host "` + inProcessHostPath + `"

func init() { touchEvents = host.NextTouch }
`

// helperPackage turns one archived helper (core plus window driver files)
// into a package of the generated module. Only the package clause and the
// ahdidentity import path change.
func helperPackage(archived, name string) ([]backend.GeneratedFile, error) {
	var files []backend.GeneratedFile
	for _, part := range []string{"core/", "window/"} {
		sources, err := guivendor.Under(archived + "/" + part)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(sources))
		for file := range sources {
			names = append(names, file)
		}
		sort.Strings(names)
		for _, file := range names {
			text := string(sources[file])
			if !strings.HasPrefix(text, "package main\n") && !strings.Contains(text, "\npackage main\n") {
				return nil, fmt.Errorf("the embedded %s file %s has no package main clause", archived, file)
			}
			text = strings.Replace(text, "package main\n", "package "+name+"\n", 1)
			text = strings.ReplaceAll(text, "\t\"ahdidentity\"\n", "\t\""+inProcessIdentityPath+"\"\n")
			files = append(files, backend.GeneratedFile{Name: path.Join("ahdinprocess", name, file), Content: text})
		}
	}
	return files, nil
}

// linkWindowing adds what an in-process GUI or Graphics program needs: the
// host loop, AhdCode's identity package, the helper package(s) with their
// in-process drivers, and the hooks that point the runtime at them.
func linkWindowing(program *backend.GeneratedProgram) (*backend.GeneratedProgram, []diagnostics.Diagnostic) {
	fail := func(err error) (*backend.GeneratedProgram, []diagnostics.Diagnostic) {
		return nil, []diagnostics.Diagnostic{workspaceFailure(err.Error())}
	}
	copyProgram := *program
	copyProgram.LinksGUICore = true
	copyProgram.Files = append([]backend.GeneratedFile(nil), program.Files...)
	for _, part := range []struct{ prefix, directory string }{{"host/", "host"}, {"identity/", "ahdidentity"}} {
		sources, err := guivendor.Under(part.prefix)
		if err != nil {
			return fail(err)
		}
		names := make([]string, 0, len(sources))
		for file := range sources {
			names = append(names, file)
		}
		sort.Strings(names)
		for _, file := range names {
			copyProgram.Files = append(copyProgram.Files, backend.GeneratedFile{Name: path.Join("ahdinprocess", part.directory, file), Content: string(sources[file])})
		}
	}
	hooks := "package main\n\nimport (\n\thost " + strconv.Quote(inProcessHostPath) + "\n"
	init := "\tAhdMainThreadHost = host.Main\n"
	if program.RequiresGUI {
		files, err := helperPackage("gui", "ahdgui")
		if err != nil {
			return fail(err)
		}
		copyProgram.Files = append(copyProgram.Files, files...)
		copyProgram.Files = append(copyProgram.Files,
			backend.GeneratedFile{Name: path.Join("ahdinprocess", "ahdgui", "inprocess_driver.go"), Content: guiDriver},
			backend.GeneratedFile{Name: path.Join("ahdinprocess", "ahdgui", "inprocess_mobile.go"), Content: guiMobileDriver})
		hooks += "\tahdguicore " + strconv.Quote(inProcessGUIPath) + "\n"
		init += "\tahdGUIInProcess = ahdguicore.Serve\n"
	}
	if program.RequiresGraphics {
		files, err := helperPackage("graphics", "ahdgraphics")
		if err != nil {
			return fail(err)
		}
		copyProgram.Files = append(copyProgram.Files, files...)
		copyProgram.Files = append(copyProgram.Files,
			backend.GeneratedFile{Name: path.Join("ahdinprocess", "ahdgraphics", "inprocess_driver.go"), Content: graphicsDriver},
			backend.GeneratedFile{Name: path.Join("ahdinprocess", "ahdgraphics", "inprocess_mobile.go"), Content: graphicsMobileDriver})
		hooks += "\tahdgraphicscore " + strconv.Quote(inProcessGraphicsPath) + "\n"
		init += "\tahdGraphicsInProcess = ahdgraphicscore.Serve\n"
	}
	hooks += ")\n\n// The GUI and Graphics helpers' cores run in this program on one window\n// loop that owns the main thread; see AhdMainThreadHost.\nfunc init() {\n" + init + "}\n"
	copyProgram.Files = append(copyProgram.Files, backend.GeneratedFile{Name: "ahdcode_windowing_inprocess.go", Content: hooks})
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
