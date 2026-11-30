package build

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	backend "ahdcode/internal/backend/golang"
	"ahdcode/internal/backend/golang/ahdruntime/bcryptvendor"
	"ahdcode/internal/backend/golang/ahdruntime/codesvendor"
	"ahdcode/internal/backend/golang/ahdruntime/guivendor"
	"ahdcode/internal/backend/golang/ahdruntime/mysqlvendor"
	"ahdcode/internal/backend/golang/ahdruntime/postgresqlvendor"
	"ahdcode/internal/backend/golang/ahdruntime/sqlitevendor"
	"ahdcode/internal/backend/golang/ahdruntime/websocketvendor"
	"ahdcode/internal/diagnostics"
	"ahdcode/internal/framework"
	"ahdcode/internal/ir"
	"ahdcode/internal/lowering"
	"ahdcode/internal/module"
	"ahdcode/internal/source"
)

// Result carries every stage's outcome for one compilation.
type Result struct {
	Compilation *module.CompilationResult
	IR          *ir.Compilation
	Program     *backend.GeneratedProgram
	Diagnostics []diagnostics.Diagnostic
	Files       map[source.FileID]source.File
	// SourcePaths lists every local .ahd file this attempt depends on: the
	// entry, every require(...)-resolved file (deterministic order), and
	// every require(...) target this attempt named but could not load, so a
	// caller such as `ahdcode dev` can watch a path that does not exist yet
	// and rebuild automatically once it is created. Always includes at least
	// the entry path when resolution reached that far.
	SourcePaths []string
}

// HasErrors reports whether compilation failed.
func (result Result) HasErrors() bool {
	for _, item := range result.Diagnostics {
		if item.Severity == diagnostics.SeverityError {
			return true
		}
	}
	return false
}

// Compile runs the full frontend, lowering, IR validation, and Go generation
// chain for one entry module. Each stage consumes the previous stage's
// decisions instead of repeating them.
func Compile(entryPath string) Result {
	compiler := module.NewCompiler(module.FileResolver{}, module.FileLoader{})
	compilation := compiler.Compile(entryPath)
	result := Result{Compilation: &compilation, Files: make(map[source.FileID]source.File)}
	for _, current := range compilation.Modules {
		if current == nil {
			continue
		}
		if current.File.ID != 0 {
			result.Files[current.File.ID] = current.File
			// A bundled first-party module has no file on disk: its source is
			// embedded in the compiler. It still needs a source.File so its
			// diagnostics render, but `ahdcode dev` must never add its virtual
			// path to the watch set -- there is nothing there to change, and a
			// watcher pointed at it would report a permanently missing file.
			if !framework.IsVirtualPath(current.File.Path) {
				result.SourcePaths = append(result.SourcePaths, current.File.Path)
			}
		}
		for _, required := range current.RequiredFiles {
			result.Files[required.ID] = required
			result.SourcePaths = append(result.SourcePaths, required.Path)
		}
		result.SourcePaths = append(result.SourcePaths, current.UnresolvedRequires...)
	}
	for _, item := range compilation.Diagnostics {
		result.Diagnostics = append(result.Diagnostics, item.Diagnostic)
	}
	if compilation.HasErrors() {
		return result
	}
	lowered := lowering.LowerCompilation(compilation)
	result.Diagnostics = append(result.Diagnostics, lowered.Diagnostics...)
	if lowered.HasErrors() || lowered.Compilation == nil {
		return result
	}
	result.IR = lowered.Compilation
	program, generated := backend.Generate(lowered.Compilation)
	result.Diagnostics = append(result.Diagnostics, generated...)
	if result.HasErrors() {
		return result
	}
	result.Program = program
	return result
}

// Workspace is a controlled temporary directory holding one generated Go
// program. Generated sources never touch the user's source tree.
type Workspace struct {
	Directory string
	toolchain string
	vendored  bool
}

const workspaceModule = "module ahdcodeprogram\n\ngo 1.25\n"

// NewWorkspace materializes a generated program in a private directory. A
// program that uses MySQL gets github.com/go-sql-driver/mysql's exact pinned
// source written into vendor/ from the copy embedded in AhdCode itself (see
// ahdruntime/mysqlvendor), so its build never touches the network or the
// local Go module cache -- every other generated program keeps today's bare,
// dependency-free go.mod untouched.
func NewWorkspace(program *backend.GeneratedProgram) (*Workspace, []diagnostics.Diagnostic) {
	toolchain, err := FindGoToolchain()
	if err != nil {
		return nil, []diagnostics.Diagnostic{missingToolchain(err)}
	}
	if program != nil && program.LinksSQLiteEngine {
		if failures := checkInProcessToolchain(toolchain); len(failures) != 0 {
			return nil, failures
		}
	}
	directory, err := os.MkdirTemp("", "ahdcode-build-")
	if err != nil {
		return nil, []diagnostics.Diagnostic{workspaceFailure("could not create a temporary build workspace: " + err.Error())}
	}
	workspace := &Workspace{Directory: directory, toolchain: toolchain}
	trees := workspaceVendorTrees(program)
	goMod, goSum := workspaceModule, ""
	switch {
	case len(trees) == 1 && program.RequiresMySQL:
		// A MySQL-only program keeps exactly the workspace it always had.
		goMod, goSum = mysqlvendor.GoMod, mysqlvendor.GoSum
	case len(trees) > 0:
		goMod, goSum = composedGoMod(trees), composedGoSum(trees)
	}
	workspace.vendored = len(trees) > 0
	if err := os.WriteFile(filepath.Join(directory, "go.mod"), []byte(goMod), 0o600); err != nil {
		workspace.Close()
		return nil, []diagnostics.Diagnostic{workspaceFailure("could not write the generated go.mod: " + err.Error())}
	}
	if workspace.vendored {
		if err := os.WriteFile(filepath.Join(directory, "go.sum"), []byte(goSum), 0o600); err != nil {
			workspace.Close()
			return nil, []diagnostics.Diagnostic{workspaceFailure("could not write the generated go.sum: " + err.Error())}
		}
		if err := writeVendorTrees(directory, trees); err != nil {
			workspace.Close()
			return nil, []diagnostics.Diagnostic{workspaceFailure("could not stage the vendored dependency source: " + err.Error())}
		}
	}
	for _, file := range program.Files {
		// A name is compiler-chosen; one with a directory (the in-process
		// engine's packages) must still stay inside the workspace.
		if !fs.ValidPath(file.Name) {
			workspace.Close()
			return nil, []diagnostics.Diagnostic{workspaceFailure("generated source has an invalid name " + strconv.Quote(file.Name))}
		}
		target := filepath.Join(directory, filepath.FromSlash(file.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			workspace.Close()
			return nil, []diagnostics.Diagnostic{workspaceFailure("could not write generated source " + file.Name + ": " + err.Error())}
		}
		if err := os.WriteFile(target, []byte(file.Content), 0o600); err != nil {
			workspace.Close()
			return nil, []diagnostics.Diagnostic{workspaceFailure("could not write generated source " + file.Name + ": " + err.Error())}
		}
	}
	return workspace, nil
}

func missingToolchain(err error) diagnostics.Diagnostic {
	return diagnostics.Diagnostic{
		Code: backend.CodeMissingToolchain, Severity: diagnostics.SeverityError,
		Message: "the Go toolchain is required to build AhdCode programs: " + err.Error(),
		Hint:    "install Go and make the go command reachable from PATH",
	}
}

// launchFailure reports a native executable that was built but could not be
// started. It is deliberately separate from workspaceFailure: once a binary
// exists, "check the available disk space" is the wrong thing to tell someone,
// and it hides the two situations that actually occur — a missing artifact and
// an operating system that refused to start one that is present.
func launchFailure(executable string, err error) diagnostics.Diagnostic {
	hint := "the executable exists but the operating system refused to start it; check whether a security tool is blocking it"
	if _, statErr := os.Stat(executable); statErr != nil {
		hint = "the build reported success but left no executable at that path"
	}
	return diagnostics.Diagnostic{
		Code:     backend.CodeWorkspaceFailure,
		Severity: diagnostics.SeverityError,
		Message:  "could not run the generated executable " + executable + ": " + err.Error(),
		Hint:     hint,
	}
}

func workspaceFailure(message string) diagnostics.Diagnostic {
	return diagnostics.Diagnostic{
		Code: backend.CodeWorkspaceFailure, Severity: diagnostics.SeverityError, Message: message,
		Hint: "check the temporary directory permissions and available disk space",
	}
}

// Close removes the temporary workspace.
func (workspace *Workspace) Close() {
	if workspace == nil || workspace.Directory == "" {
		return
	}
	_ = os.RemoveAll(workspace.Directory)
}

// vendorTree is one pinned dependency tree embedded in the ahdcode binary.
type vendorTree struct {
	files fs.ReadFileFS
	// archived, when set, supplies the tree's files instead of files: the
	// SQLite engine graph is embedded as one compressed archive.
	archived func() (map[string][]byte, error)
	requires []string
	sum      string
}

// workspaceVendorTrees lists the embedded trees a generated program needs:
// github.com/go-sql-driver/mysql (with filippo.io/edwards25519) for MySQL,
// github.com/boombuler/barcode for QR and barcode encoding,
// github.com/coder/websocket for WebSocket endpoints, and the
// github.com/jackc/pgx/v5 graph for PostgreSQL. The trees never share a
// module (see vendor_trees_test.go), so any combination composes cleanly.
func workspaceVendorTrees(program *backend.GeneratedProgram) []vendorTree {
	var trees []vendorTree
	if program != nil && program.RequiresMySQL {
		trees = append(trees, vendorTree{files: mysqlvendor.Vendor, requires: mysqlvendor.Requires, sum: mysqlvendor.GoSum})
	}
	if program != nil && program.RequiresCodes {
		trees = append(trees, vendorTree{files: codesvendor.Vendor, requires: codesvendor.Requires, sum: codesvendor.GoSum})
	}
	if program != nil && program.RequiresWebSocket {
		trees = append(trees, vendorTree{files: websocketvendor.Vendor, requires: websocketvendor.Requires, sum: websocketvendor.GoSum})
	}
	if program != nil && program.RequiresPostgreSQL {
		trees = append(trees, vendorTree{files: postgresqlvendor.Vendor, requires: postgresqlvendor.Requires, sum: postgresqlvendor.GoSum})
	}
	if program != nil && program.RequiresBcrypt {
		trees = append(trees, vendorTree{files: bcryptvendor.Vendor, requires: bcryptvendor.Requires, sum: bcryptvendor.GoSum})
	}
	if program != nil && program.LinksSQLiteEngine {
		trees = append(trees, vendorTree{archived: sqlitevendor.Files, requires: sqlitevendor.Requires, sum: sqlitevendor.GoSum})
	}
	if program != nil && program.LinksGUICore {
		trees = append(trees, vendorTree{archived: guivendor.Files, requires: guivendor.Requires, sum: guivendor.GoSum})
	}
	return trees
}

// composedGoMod is the go.mod for a workspace that vendors more than one
// tree: every tree's require lines in one sorted block. Trees may share a
// module at the same version (the GUI core's x/text and x/sys are also in the
// PostgreSQL and SQLite trees); it is required once, directly if any tree
// requires it directly.
func composedGoMod(trees []vendorTree) string {
	chosen := map[string]string{}
	for _, tree := range trees {
		for _, requirement := range tree.requires {
			module := strings.Fields(requirement)[0]
			if previous, seen := chosen[module]; !seen || strings.HasSuffix(previous, "// indirect") {
				chosen[module] = requirement
			}
		}
	}
	requires := make([]string, 0, len(chosen))
	for _, requirement := range chosen {
		requires = append(requires, requirement)
	}
	sort.Strings(requires)
	return workspaceModule + "\nrequire (\n\t" + strings.Join(requires, "\n\t") + "\n)\n"
}

func composedGoSum(trees []vendorTree) string {
	seen := map[string]bool{}
	var lines []string
	for _, tree := range trees {
		for _, line := range strings.Split(strings.TrimSpace(tree.sum), "\n") {
			if !seen[line] {
				seen[line] = true
				lines = append(lines, line)
			}
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

// writeVendorTrees copies the embedded, pinned dependency source into
// directory/vendor, exactly as `go mod vendor` produced each tree at AhdCode
// development time. Nothing here regenerates or refetches a tree: it is a
// plain file copy of source embedded into the ahdcode binary itself. Each tree
// carries its own vendor/modules.txt; their module sections are merged in
// module-path order, the order `go mod vendor` writes. A module two trees
// share must be the same version with identical files; its package lists are
// united. Anything else is an error, never a silent choice.
func writeVendorTrees(directory string, trees []vendorTree) error {
	files := map[string][]byte{}
	var sections []string
	add := func(name string, content []byte) error {
		if name == "vendor/modules.txt" {
			sections = append(sections, vendorModuleSections(string(content))...)
			return nil
		}
		if previous, seen := files[name]; seen && !bytes.Equal(previous, content) {
			return fmt.Errorf("two vendored trees disagree about %s", name)
		}
		files[name] = content
		return nil
	}
	for _, tree := range trees {
		if tree.archived != nil {
			archived, err := tree.archived()
			if err != nil {
				return err
			}
			for name, content := range archived {
				if err := add(name, content); err != nil {
					return err
				}
			}
			continue
		}
		err := fs.WalkDir(tree.files, "vendor", func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			content, err := tree.files.ReadFile(path)
			if err != nil {
				return err
			}
			return add(path, content)
		})
		if err != nil {
			return err
		}
	}
	modules, err := mergeVendorModuleSections(sections)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		target := filepath.Join(directory, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, files[name], 0o600); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(directory, "vendor"), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "vendor", "modules.txt"), []byte(modules), 0o600)
}

// mergeVendorModuleSections joins modules.txt sections from several trees.
// Sections for the same "# module version" header are united: their "##"
// lines must agree and their package lines are combined and sorted. The
// same module at two versions cannot be composed.
func mergeVendorModuleSections(sections []string) (string, error) {
	type section struct {
		marks    string
		packages map[string]bool
	}
	merged := map[string]*section{}
	versions := map[string]string{}
	for _, text := range sections {
		lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
		header := lines[0]
		fields := strings.Fields(strings.TrimPrefix(header, "# "))
		if len(fields) >= 2 {
			if version, seen := versions[fields[0]]; seen && version != fields[1] {
				return "", fmt.Errorf("vendored trees need %s at both %s and %s", fields[0], version, fields[1])
			}
			versions[fields[0]] = fields[1]
		}
		var marks []string
		packages := map[string]bool{}
		for _, line := range lines[1:] {
			if strings.HasPrefix(line, "## ") {
				marks = append(marks, line)
			} else if line != "" {
				packages[line] = true
			}
		}
		current, seen := merged[header]
		if !seen {
			merged[header] = &section{marks: strings.Join(marks, "\n"), packages: packages}
			continue
		}
		if current.marks != strings.Join(marks, "\n") {
			return "", fmt.Errorf("vendored trees disagree about %s", header)
		}
		for name := range packages {
			current.packages[name] = true
		}
	}
	headers := make([]string, 0, len(merged))
	for header := range merged {
		headers = append(headers, header)
	}
	sort.Strings(headers)
	var output strings.Builder
	for _, header := range headers {
		current := merged[header]
		output.WriteString(header + "\n")
		if current.marks != "" {
			output.WriteString(current.marks + "\n")
		}
		names := make([]string, 0, len(current.packages))
		for name := range current.packages {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			output.WriteString(name + "\n")
		}
	}
	return output.String(), nil
}

// vendorModuleSections splits a vendor/modules.txt into one section per
// module: the "# module version" line and every line up to the next one.
func vendorModuleSections(content string) []string {
	var sections []string
	for _, line := range strings.SplitAfter(content, "\n") {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "# ") || len(sections) == 0 {
			sections = append(sections, line)
			continue
		}
		sections[len(sections)-1] += line
	}
	return sections
}

// BuildExecutable compiles the generated program to a native executable.
// Process arguments are passed directly; no shell interpolation occurs. A
// vendored workspace builds with -mod=vendor, GOFLAGS=-mod=vendor,
// GOPROXY=off, and GOSUMDB=off, so it can never reach the network or the
// local module cache even if the environment would otherwise permit it.
func (workspace *Workspace) BuildExecutable(outputPath string) []diagnostics.Diagnostic {
	return workspace.buildFor(outputPath, Target{}, nil)
}

// Target is a platform to build for; the zero Target is this computer.
type Target struct {
	OS   string
	Arch string
}

// buildFor builds the workspace for a target, with extra linker flags.
func (workspace *Workspace) buildFor(outputPath string, target Target, ldflags []string) []diagnostics.Diagnostic {
	absolute, err := filepath.Abs(outputPath)
	if err != nil {
		return []diagnostics.Diagnostic{workspaceFailure("could not resolve the output path: " + err.Error())}
	}
	args := []string{"build", "-trimpath"}
	if len(ldflags) > 0 {
		args = append(args, "-ldflags="+strings.Join(ldflags, " "))
	}
	env := append(os.Environ(), "GOTOOLCHAIN=local")
	if target.OS != "" {
		// A packaged application is pure Go, so any supported target builds
		// here without a C toolchain.
		env = append(env, "GOOS="+target.OS, "GOARCH="+target.Arch, "CGO_ENABLED=0")
	}
	// A user GOROOT must not redirect a bundled executable into another Go installation.
	if filepath.Base(filepath.Dir(filepath.Dir(workspace.toolchain))) == "go" {
		env = append(env, "GOROOT="+filepath.Dir(filepath.Dir(workspace.toolchain)))
	}
	if workspace.vendored {
		args = append(args, "-mod=vendor")
		env = append(env, "GOFLAGS="+os.Getenv("GOFLAGS")+" -mod=vendor", "GOPROXY=off", "GOSUMDB=off")
	}
	args = append(args, "-o", absolute, ".")
	command := exec.Command(workspace.toolchain, args...)
	command.Dir = workspace.Directory
	command.Env = env
	output, err := command.CombinedOutput()
	if err == nil {
		return nil
	}
	message := strings.TrimSpace(string(output))
	if message == "" {
		message = err.Error()
	}
	return []diagnostics.Diagnostic{{
		Code: backend.CodeBuildFailure, Severity: diagnostics.SeverityError,
		Message: "go build failed for the generated program:\n" + message,
		Hint:    "this is a code generation defect; report the failing AhdCode program",
	}}
}

// PackagedBuild describes the main executable of an application made by
// `ahdcode package`.
type PackagedBuild struct {
	Target Target
	// Files are extra generated files, such as the Windows icon resource.
	Files []backend.GeneratedFile
	// LinkerFlags are extra linker flags, such as the Windows GUI subsystem.
	LinkerFlags []string
}

// BuildPackagedProgram compiles an already compiled program into a packaged
// application's main executable. It records no installation hint: the
// program finds its helpers only inside its own application.
func BuildPackagedProgram(program *backend.GeneratedProgram, outputPath string, options PackagedBuild) []diagnostics.Diagnostic {
	copyProgram := *program
	copyProgram.Files = append([]backend.GeneratedFile(nil), program.Files...)
	copyProgram.Files = append(copyProgram.Files, backend.GeneratedFile{Name: "ahdcode_packaged_application.go",
		Content: "package main\n\nfunc init() { AhdPackagedStart() }\n"})
	copyProgram.Files = append(copyProgram.Files, options.Files...)
	workspace, failures := NewWorkspace(&copyProgram)
	if len(failures) != 0 {
		return failures
	}
	defer workspace.Close()
	return workspace.buildFor(outputPath, options.Target, options.LinkerFlags)
}

// DefaultOutputPath is the conventional executable name for an entry module.
func DefaultOutputPath(entryPath string) string {
	base := filepath.Base(entryPath)
	name := strings.TrimSuffix(base, filepath.Ext(base))
	if name == "" {
		name = "program"
	}
	directory, err := os.Getwd()
	if err != nil {
		return name
	}
	return ExecutablePath(filepath.Join(directory, name))
}

// BuildProgram compiles one entry module into a native executable at
// outputPath. An empty outputPath uses the conventional default.
func BuildProgram(entryPath, outputPath string) (string, Result) {
	return BuildProgramWith(entryPath, outputPath, Options{})
}

// BuildProgramWith is BuildProgram with explicit Options.
func BuildProgramWith(entryPath, outputPath string, options Options) (string, Result) {
	result := Compile(entryPath)
	if result.HasErrors() || result.Program == nil {
		return "", result
	}
	if outputPath == "" {
		outputPath = DefaultOutputPath(entryPath)
	}
	// An explicit -o is honoured, but still has to name something this platform
	// can actually launch.
	outputPath = ExecutablePath(outputPath)
	if options.InProcess {
		program, failures := configureInProcess(result.Program, options)
		if len(failures) != 0 {
			result.Diagnostics = append(result.Diagnostics, failures...)
			return "", result
		}
		result.Program = program
	}
	result.Program = configureLatexRuntime(result.Program)
	result.Program = configurePlotRuntime(result.Program)
	result.Program = configureNumericRuntime(result.Program)
	result.Program = configureSQLiteRuntime(result.Program)
	result.Program = configureGraphicsRuntime(result.Program)
	result.Program = configureGUIRuntime(result.Program)
	result.Program = configurePlotViewRuntime(result.Program)
	workspace, failures := NewWorkspace(result.Program)
	if len(failures) != 0 {
		result.Diagnostics = append(result.Diagnostics, failures...)
		return "", result
	}
	defer workspace.Close()
	result.Diagnostics = append(result.Diagnostics, workspace.BuildExecutable(outputPath)...)
	if result.HasErrors() {
		return "", result
	}
	return outputPath, result
}

// runExecutable produces the native executable for one generated program and
// the cleanup its workspace needs.
//
// An identical program is built only once. The cache key covers the complete
// generated source, so a hit is only ever possible when the program that would
// be built is byte-for-byte the one already built: any change to any AhdCode
// source or imported module changes the generated text and therefore the key.
// Compilation and diagnostics have already run in full by this point, so the
// cache reuses the native build and nothing else.
func runExecutable(program *backend.GeneratedProgram) (string, func(), []diagnostics.Diagnostic) {
	nothing := func() {}
	toolchain, err := FindGoToolchain()
	if err != nil {
		return "", nothing, []diagnostics.Diagnostic{missingToolchain(err)}
	}
	cache, key, reserved := openRunCache(), "", ""
	if cache != nil {
		key = cache.key(program, toolchain)
		if executable, found := cache.lookup(key); found {
			return executable, nothing, nil
		}
		if name, ok := cache.reserve(); ok {
			reserved = name
		}
	}
	workspace, failures := NewWorkspace(program)
	if len(failures) != 0 {
		return "", nothing, failures
	}
	// A miss builds straight into the cache directory when one is available,
	// so publishing the result is a rename rather than a copy.
	executable := reserved
	if executable == "" {
		executable = ExecutablePath(filepath.Join(workspace.Directory, "ahdcode-program"))
	}
	if built := workspace.BuildExecutable(executable); len(built) != 0 {
		workspace.Close()
		if reserved != "" {
			_ = os.Remove(reserved)
		}
		return "", nothing, built
	}
	if reserved == "" {
		// Without a cache the executable lives in the workspace, so the
		// workspace has to outlive the run.
		return executable, workspace.Close, nil
	}
	workspace.Close()
	if published, ok := cache.publish(key, reserved); ok {
		return published, nothing, nil
	}
	// The build succeeded but could not be published; run it where it is and
	// remove it afterwards rather than leaving a stray file behind.
	return reserved, func() { _ = os.Remove(reserved) }, nil
}

// RunProgram builds one entry module into a temporary executable and runs it,
// propagating its standard streams and exit code.
func RunProgram(entryPath string, arguments []string, stdin *os.File, stdout, stderr *os.File) (int, Result) {
	return RunProgramIO(entryPath, arguments, stdin, stdout, stderr)
}

// RunProgramIO is the stream-generic form used by the REPL and tests. It keeps
// file compilation and interactive execution on the exact same compiler,
// lowering, backend, native-build, and runtime path.
func RunProgramIO(entryPath string, arguments []string, stdin io.Reader, stdout, stderr io.Writer) (int, Result) {
	return RunProgramObserved(entryPath, arguments, stdin, stdout, stderr, nil)
}

// RunProgramObserved is RunProgramIO with one hook invoked after the compiled
// program has started, carrying the running process. The CLI uses it to own
// that process for `ahdcode kill` and to write an AhdCode run descriptor;
// every other caller passes nil and behaves exactly as before.
func RunProgramObserved(entryPath string, arguments []string, stdin io.Reader, stdout, stderr io.Writer, started func(process *os.Process)) (int, Result) {
	result := Compile(entryPath)
	if result.HasErrors() || result.Program == nil {
		return 1, result
	}
	result.Program = configureLatexRuntime(result.Program)
	result.Program = configurePlotRuntime(result.Program)
	result.Program = configureNumericRuntime(result.Program)
	result.Program = configureSQLiteRuntime(result.Program)
	result.Program = configureGraphicsRuntime(result.Program)
	result.Program = configureGUIRuntime(result.Program)
	result.Program = configurePlotViewRuntime(result.Program)
	executable, cleanup, failures := runExecutable(result.Program)
	defer cleanup()
	result.Diagnostics = append(result.Diagnostics, failures...)
	if result.HasErrors() {
		return 1, result
	}
	command := exec.Command(executable, arguments...)
	command.Stdin = stdin
	command.Stdout = stdout
	command.Stderr = stderr
	command.Env = os.Environ()
	if os.Getenv("AHDCODE_RESOURCE_ROOT") == "" {
		if directory, err := filepath.Abs(filepath.Dir(entryPath)); err == nil {
			command.Env = append(command.Env, "AHDCODE_RESOURCE_ROOT="+filepath.Join(directory, "resources"))
		}
	}
	if err := command.Start(); err != nil {
		result.Diagnostics = append(result.Diagnostics, launchFailure(executable, err))
		return 1, result
	}
	if started != nil && command.Process != nil {
		started(command.Process)
	}
	if err := command.Wait(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), result
		}
		result.Diagnostics = append(result.Diagnostics, diagnostics.Diagnostic{
			Code:     backend.CodeWorkspaceFailure,
			Severity: diagnostics.SeverityError,
			Message:  "the generated program was started but did not finish normally: " + err.Error(),
			Hint:     "the program itself ran; this reports how it ended, not a compilation problem",
		})
		return 1, result
	}
	return 0, result
}

// configureLatexRuntime records the shared installation resource directory in
// programs that actually use Latex. Ordinary generated programs are unchanged.
// The runtime still validates the files and raises LatexError if an installed
// resource has been removed after build time.
func configureLatexRuntime(program *backend.GeneratedProgram) *backend.GeneratedProgram {
	if program == nil || !program.RequiresLatex {
		return program
	}
	root := findLatexRuntimeRoot()
	if root == "" {
		return program
	}
	// RequiresPlot is preserved from the original program (not just
	// RequiresLatex: true) so a program using both Latex and Plot keeps its
	// Plot hint regardless of which configure*Runtime call ran first.
	copyProgram := *program
	copyProgram.RequiresLatex = true
	copyProgram.Files = append([]backend.GeneratedFile(nil), program.Files...)
	copyProgram.Files = append(copyProgram.Files, backend.GeneratedFile{
		Name:    "ahdcode_latex_runtime.go",
		Content: "package main\n\nfunc init() { AhdLatexRuntimeHint = " + strconv.Quote(root) + " }\n",
	})
	return &copyProgram
}

// configurePlotRuntime records the shared installation resource directory in
// programs that actually use Plot, mirroring configureLatexRuntime. The
// runtime still validates the helper exists and raises PlotError if it is
// missing at run time.
func configurePlotRuntime(program *backend.GeneratedProgram) *backend.GeneratedProgram {
	if program == nil || !program.RequiresPlot {
		return program
	}
	root := findPlotRuntimeRoot()
	if root == "" {
		return program
	}
	copyProgram := *program
	copyProgram.RequiresPlot = true
	copyProgram.Files = append([]backend.GeneratedFile(nil), program.Files...)
	copyProgram.Files = append(copyProgram.Files, backend.GeneratedFile{
		Name:    "ahdcode_plot_runtime.go",
		Content: "package main\n\nfunc init() { AhdPlotRuntimeHint = " + strconv.Quote(root) + " }\n",
	})
	return &copyProgram
}

// configureNumericRuntime preserves every unrelated runtime requirement while
// adding the installed ahdnumeric discovery hint.
func configureNumericRuntime(program *backend.GeneratedProgram) *backend.GeneratedProgram {
	if program == nil || !program.RequiresNumeric {
		return program
	}
	root := findNumericRuntimeRoot()
	if root == "" {
		return program
	}
	copyProgram := *program
	copyProgram.RequiresNumeric = true
	copyProgram.Files = append([]backend.GeneratedFile(nil), program.Files...)
	copyProgram.Files = append(copyProgram.Files, backend.GeneratedFile{Name: "ahdcode_numeric_runtime.go", Content: "package main\n\nfunc init() { AhdNumericRuntimeHint = " + strconv.Quote(root) + " }\n"})
	return &copyProgram
}

// configureSQLiteRuntime records the installed ahdsqlite helper's directory
// in programs that actually use SQLite, mirroring configureNumericRuntime.
// The runtime still validates the helper exists and raises SQLiteError if it
// is missing at run time.
func configureSQLiteRuntime(program *backend.GeneratedProgram) *backend.GeneratedProgram {
	// A linked engine needs no helper, so no installation path is recorded.
	if program == nil || !program.RequiresSQLite || program.LinksSQLiteEngine {
		return program
	}
	root := findHelperRuntimeRoot("ahdsqlite", "AHDCODE_SQLITE_RUNTIME")
	if root == "" {
		return program
	}
	copyProgram := *program
	copyProgram.RequiresSQLite = true
	copyProgram.Files = append([]backend.GeneratedFile(nil), program.Files...)
	copyProgram.Files = append(copyProgram.Files, backend.GeneratedFile{Name: "ahdcode_sqlite_runtime_hint.go", Content: "package main\n\nfunc init() { AhdSQLiteRuntimeHint = " + strconv.Quote(root) + " }\n"})
	return &copyProgram
}

// configureGraphicsRuntime records the installed ahdgraphics helper's
// directory in programs that use Graphics, mirroring configureSQLiteRuntime.
// The runtime still checks that the helper exists and raises GraphicsError if
// it is missing when a Canvas is opened.
func configureGraphicsRuntime(program *backend.GeneratedProgram) *backend.GeneratedProgram {
	if program == nil || !program.RequiresGraphics || program.LinksGUICore {
		return program
	}
	root := findHelperRuntimeRoot("ahdgraphics", "AHDCODE_GRAPHICS_RUNTIME")
	if root == "" {
		return program
	}
	copyProgram := *program
	copyProgram.Files = append([]backend.GeneratedFile(nil), program.Files...)
	copyProgram.Files = append(copyProgram.Files, backend.GeneratedFile{Name: "ahdcode_graphics_runtime_hint.go", Content: "package main\n\nfunc init() { AhdGraphicsRuntimeHint = " + strconv.Quote(root) + " }\n"})
	return &copyProgram
}

// configureGUIRuntime records the installed ahdgui helper's directory in
// programs that use GUI, exactly like configureGraphicsRuntime. The runtime
// still checks that the helper exists and raises GUIError if it is missing
// when a Window is opened.
//
// A program that uses Plot needs the same hint even when it opens no window
// of its own: the Plot viewer's Save asks ahdgui for the save dialog, and a
// program compiled to a temporary directory has no other way to find it.
func configureGUIRuntime(program *backend.GeneratedProgram) *backend.GeneratedProgram {
	// A linked GUI core needs no helper, so no installation path is recorded.
	if program == nil || (!program.RequiresGUI && !program.RequiresPlot) || program.LinksGUICore {
		return program
	}
	root := findHelperRuntimeRoot("ahdgui", "AHDCODE_GUI_RUNTIME")
	if root == "" {
		return program
	}
	copyProgram := *program
	copyProgram.Files = append([]backend.GeneratedFile(nil), program.Files...)
	copyProgram.Files = append(copyProgram.Files, backend.GeneratedFile{Name: "ahdcode_gui_runtime_hint.go", Content: "package main\n\nfunc init() { AhdGUIRuntimeHint = " + strconv.Quote(root) + " }\n"})
	return &copyProgram
}

// configurePlotViewRuntime records where the interactive Plot viewer
// (ahdplotview) is installed, for a program that uses Plot, so Chart.show and
// Figure.show find the viewer of the installation that compiled them.
func configurePlotViewRuntime(program *backend.GeneratedProgram) *backend.GeneratedProgram {
	if program == nil || !program.RequiresPlot {
		return program
	}
	root := findHelperRuntimeRoot("ahdplotview", "AHDCODE_PLOTVIEW_RUNTIME")
	if root == "" {
		return program
	}
	copyProgram := *program
	copyProgram.Files = append([]backend.GeneratedFile(nil), program.Files...)
	copyProgram.Files = append(copyProgram.Files, backend.GeneratedFile{Name: "ahdcode_plotview_runtime_hint.go", Content: "package main\n\nfunc init() { AhdPlotViewRuntimeHint = " + strconv.Quote(root) + " }\n"})
	return &copyProgram
}

// findHelperRuntimeRoot locates the directory holding one bundled helper
// executable: an explicit override (a file or its directory), then the
// compiler's own bin/ directory, then a sibling libexec/ahdcode/ directory.
func findHelperRuntimeRoot(name, override string) string {
	if filepath.Ext(os.Args[0]) == ".exe" {
		name += ".exe"
	}
	var candidates []string
	if custom := os.Getenv(override); custom != "" {
		if info, err := os.Stat(custom); err == nil && info.Mode().IsRegular() {
			candidates = append(candidates, filepath.Dir(custom))
		} else {
			candidates = append(candidates, custom)
		}
	}
	if bin, ok := compilerBinDirectory(); ok {
		candidates = append(candidates, bin, filepath.Join(bin, "..", "libexec", "ahdcode"))
	}
	for _, candidate := range candidates {
		helper := filepath.Join(filepath.Clean(candidate), name)
		if info, err := os.Stat(helper); err == nil && info.Mode().IsRegular() {
			if absolute, err := filepath.Abs(candidate); err == nil {
				return absolute
			}
		}
	}
	return ""
}

func findNumericRuntimeRoot() string {
	name := "ahdnumeric"
	if filepath.Ext(os.Args[0]) == ".exe" {
		name += ".exe"
	}
	var candidates []string
	if custom := os.Getenv("AHDCODE_NUMERIC_RUNTIME"); custom != "" {
		if info, err := os.Stat(custom); err == nil && info.Mode().IsRegular() {
			candidates = append(candidates, filepath.Dir(custom))
		} else {
			candidates = append(candidates, custom)
		}
	}
	if bin, ok := compilerBinDirectory(); ok {
		candidates = append(candidates, bin, filepath.Join(bin, "..", "libexec", "ahdcode"))
	}
	for _, candidate := range candidates {
		helper := filepath.Join(filepath.Clean(candidate), name)
		if info, err := os.Stat(helper); err == nil && info.Mode().IsRegular() {
			if absolute, err := filepath.Abs(candidate); err == nil {
				return absolute
			}
		}
	}
	return ""
}

// findPlotRuntimeRoot locates the directory holding the bundled ahdplot
// renderer helper, the same way findLatexRuntimeRoot locates the Tectonic
// bundle: an explicit override, then a path relative to the compiler's own
// executable (bin/ or a sibling libexec/ahdcode/ directory).
func findPlotRuntimeRoot() string {
	name := "ahdplot"
	if filepath.Ext(os.Args[0]) == ".exe" {
		name = "ahdplot.exe"
	}
	var candidates []string
	if custom := os.Getenv("AHDCODE_PLOT_RUNTIME"); custom != "" {
		candidates = append(candidates, filepath.Dir(custom))
	}
	if bin, ok := compilerBinDirectory(); ok {
		candidates = append(candidates, bin, filepath.Join(bin, "..", "libexec", "ahdcode"))
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		candidate = filepath.Clean(candidate)
		helper := filepath.Join(candidate, name)
		if info, err := os.Stat(helper); err == nil && info.Mode().IsRegular() {
			absolute, err := filepath.Abs(candidate)
			if err == nil {
				return absolute
			}
		}
	}
	return ""
}

func findLatexRuntimeRoot() string {
	candidates := []string{os.Getenv("AHDCODE_LATEX_RUNTIME")}
	if bin, ok := compilerBinDirectory(); ok {
		candidates = append(candidates,
			filepath.Join(bin, "latex"),
			filepath.Join(bin, "..", "libexec", "ahdcode", "latex"),
		)
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		candidate = filepath.Clean(candidate)
		engine := filepath.Join(candidate, "tectonic")
		if filepath.Ext(os.Args[0]) == ".exe" {
			engine += ".exe"
		}
		bundle := filepath.Join(candidate, "ahdcode-latex.ttb")
		engineInfo, engineError := os.Stat(engine)
		bundleInfo, bundleError := os.Stat(bundle)
		if engineError == nil && bundleError == nil && engineInfo.Mode().IsRegular() && bundleInfo.Mode().IsRegular() {
			absolute, err := filepath.Abs(candidate)
			if err == nil {
				return absolute
			}
		}
	}
	return ""
}
