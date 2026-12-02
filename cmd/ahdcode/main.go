// Command ahdcode is the AhdCode compiler driver.
//
//	ahdcode build path/to/program.ahd [-o output]
//	ahdcode run   path/to/program.ahd [-- program arguments]
package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ahdcode/internal/ahdversion"
	"ahdcode/internal/build"
	"ahdcode/internal/diagnostics"
	"ahdcode/internal/formatter"
	"ahdcode/internal/initweb"
	"ahdcode/internal/lsp"
	"ahdcode/internal/packaging"
	"ahdcode/internal/repl"
	"ahdcode/internal/source"

	"golang.org/x/term"
)

var usage = version + ` toolchain

usage:
  ahdcode                                    start the interactive REPL
  ahdcode init  web [empty|basic|admin|mvc|crud]  initialize this directory as a Web app
  ahdcode pwa init [--name NAME] [--short-name NAME]
                                             add optional PWA files to a Web app
  ahdcode databases                          start AhdDataStudio at ahddatabasestudio.test
  ahdcode databases list                     list registered local databases
  ahdcode databases add <file.db>            register a SQLite file with AhdDataStudio
  ahdcode databases remove <file.db>         forget a SQLite file (the file is kept)
  ahdcode migrate new <name> [--dir <dir>]   create the next migration file
  ahdcode migrate status --db <file> [--dir <dir>]
                                             list applied and pending migrations
  ahdcode migrate up --db <file> [--dir <dir>]
                                             apply pending SQLite migrations
  ahdcode migrate down --db <file> [--steps <n>] [--dir <dir>]
                                             roll back applied migrations that have a down script
  ahdcode build <entry.ahd> [-o <output>] [--inprocess]
                                             compile to a native executable
  ahdcode check <entry.ahd> [--format text|json]  check source without building
  ahdcode doctor mobile                      check the Android and iOS build tools (changes nothing)
  ahdcode package <entry.ahd> [--name <name>] [--output <folder>] [--icon <icon.png>]
                  [--target <os-arch>] [--helpers <folder>] [--console] [--web [--pwa]]
                  [--inprocess] [--app-id <id>] [--version-code <n>] [--version-name <text>]
                  [--release --keystore <file> --key-alias <alias>] [--format apk|aab]
                  [--sign-identity <identity> --provisioning-profile <file>]
                                             make a desktop, Web, Android (--target android-arm64)
                                             or iOS (--target ios-arm64, ios-simulator) package
  ahdcode run   <entry.ahd> [-- <args>...]   compile and run
  ahdcode dev   [--https [--cert FILE --key FILE]] <entry.ahd>
                                            watch, rebuild, and restart on save
  ahdcode stop  <app.dev|app.run>            gracefully stop a dev or run session
  ahdcode kill  [--force] <app.dev|app.run>  forcibly stop a dev or run session
  ahdcode local status                       show local routes and the local router
  ahdcode local hosts [apply|remove]         manage AhdCode's block in the hosts file
  ahdcode format [--check] <file.ahd|folder>...  canonicalize sources in place
  ahdcode lsp                                start the language server (stdio)
  ahdcode --help                             show this help
  ahdcode --version                          print the compiler version

stop vs kill:
  stop  requests a graceful shutdown and waits (up to a few seconds) to
        confirm the process actually exited.
  kill  forces immediate termination. For app.dev this always stops both
        the dev controller and its current child; for app.run, --force
        escalates from the default graceful signal to an immediate one.

local development:
  ahdcode dev gives an HTTP Web application a .test name derived from
  APP_HOST and serves it through a loopback-only router, so a project
  configured for ahdakademi.com opens at http://ahdakademi.test/ while
  still binding its own SERVER_HOST:SERVER_PORT. The logical URL and the
  bind address are reported separately and neither replaces the other.
`

const version = ahdversion.Display

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(arguments []string) int {
	return runWithIO(arguments, os.Stdin, os.Stdout, os.Stderr)
}

func runWithIO(arguments []string, input io.Reader, output, errorOutput io.Writer) int {
	if len(arguments) == 0 {
		return repl.Run(input, output, errorOutput, version)
	}
	switch arguments[0] {
	case "init":
		return runInit(arguments[1:], input, output, errorOutput)
	case "pwa":
		return runPWA(arguments[1:], output, errorOutput)
	case "databases":
		return runDatabases(arguments[1:], input, output, errorOutput)
	case "migrate":
		return runMigrate(arguments[1:], output, errorOutput)
	case "build":
		return runBuild(arguments[1:], output, errorOutput)
	case "check":
		return runCheck(arguments[1:], output, errorOutput)
	case "doctor":
		return runDoctor(arguments[1:], output, errorOutput)
	case "package":
		return runPackage(arguments[1:], output, errorOutput)
	case "run":
		return runRun(arguments[1:], input, output, errorOutput)
	case "dev":
		return runDev(arguments[1:], output, errorOutput)
	case "local":
		return runLocal(arguments[1:], input, output, errorOutput)
	case "stop":
		return runStop(arguments[1:], output, errorOutput)
	case "kill":
		return runKill(arguments[1:], output, errorOutput)
	case "format":
		return runFormat(arguments[1:], output, errorOutput)
	case "lsp":
		return runLSP(arguments[1:], input, output, errorOutput)
	case "version", "--version", "-v":
		if len(arguments) != 1 {
			fmt.Fprintln(errorOutput, "ahdcode --version: no arguments are accepted")
			return 2
		}
		fmt.Fprintln(output, version)
		return 0
	case "help", "--help", "-h":
		if len(arguments) != 1 {
			fmt.Fprintln(errorOutput, "ahdcode --help: no arguments are accepted")
			return 2
		}
		fmt.Fprint(output, usage)
		return 0
	default:
		fmt.Fprintf(errorOutput, "unknown command %q\n\n%s", arguments[0], usage)
		return 2
	}
}

func runInit(arguments []string, input io.Reader, output, errorOutput io.Writer) int {
	if len(arguments) == 0 {
		fmt.Fprintln(errorOutput, "ahdcode init: a template name is required, as in: ahdcode init web")
		return 2
	}
	if arguments[0] != "web" {
		fmt.Fprintf(errorOutput, "ahdcode init: unsupported template %q\n", arguments[0])
		return 2
	}
	if len(arguments) > 2 {
		fmt.Fprintln(errorOutput, "ahdcode init web: only empty, basic, admin, mvc, or crud may follow")
		return 2
	}
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(errorOutput, "ahdcode init: %v\n", err)
		return 1
	}
	options := initweb.Options{
		Input:  input,
		Output: output,
		IsTTY:  isInteractive(input),
	}
	if len(arguments) == 2 {
		options.Starter = arguments[1]
	}
	if err := initweb.Web(root, output, errorOutput, options); err != nil {
		fmt.Fprintln(errorOutput, err.Error())
		return 1
	}
	return 0
}

func isInteractive(input io.Reader) bool {
	file, ok := input.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(file.Fd()))
}

func runBuild(arguments []string, outputWriter, errorOutput io.Writer) int {
	entry, output := "", ""
	var options build.Options
	for index := 0; index < len(arguments); index++ {
		switch arguments[index] {
		case "--inprocess":
			options.InProcess = true
		case "-o", "--output":
			if index+1 >= len(arguments) {
				fmt.Fprintln(errorOutput, "ahdcode build: -o requires an output path")
				return 2
			}
			index++
			output = arguments[index]
		default:
			if strings.HasPrefix(arguments[index], "-") {
				fmt.Fprintf(errorOutput, "ahdcode build: unknown flag %q\n", arguments[index])
				return 2
			}
			if entry != "" {
				fmt.Fprintln(errorOutput, "ahdcode build: exactly one entry module is expected")
				return 2
			}
			entry = arguments[index]
		}
	}
	if entry == "" {
		fmt.Fprint(errorOutput, usage)
		return 2
	}
	path, result := build.BuildProgramWith(entry, output, options)
	reportTo(errorOutput, result)
	if result.HasErrors() {
		return 1
	}
	fmt.Fprintln(outputWriter, path)
	return 0
}

func runPackage(arguments []string, outputWriter, errorOutput io.Writer) int {
	var options packaging.Options
	values := map[string]*string{"--name": &options.Name, "--output": &options.Output, "-o": &options.Output,
		"--icon": &options.Icon, "--target": &options.Target, "--helpers": &options.Helpers,
		"--app-id": &options.AppID, "--version-name": &options.VersionName,
		"--format": &options.Format, "--keystore": &options.Keystore, "--key-alias": &options.KeyAlias,
		"--sign-identity": &options.SignIdentity, "--provisioning-profile": &options.ProvisioningProfile}
	versionCode := ""
	values["--version-code"] = &versionCode
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		if argument == "--console" {
			options.Console = true
			continue
		}
		if argument == "--inprocess" {
			options.InProcess = true
			continue
		}
		if argument == "--release" {
			options.Release = true
			continue
		}
		if argument == "--web" || argument == "--pwa" {
			if argument == "--web" {
				options.Web = true
			} else {
				options.PWA = true
			}
			continue
		}
		if target, known := values[argument]; known {
			if index+1 >= len(arguments) || arguments[index+1] == "" {
				fmt.Fprintf(errorOutput, "ahdcode package: %s requires a value\n", argument)
				return 2
			}
			index++
			*target = arguments[index]
			continue
		}
		if strings.HasPrefix(argument, "-") {
			fmt.Fprintf(errorOutput, "ahdcode package: unknown flag %q\n", argument)
			return 2
		}
		if options.Entry != "" {
			fmt.Fprintln(errorOutput, "ahdcode package: exactly one entry module is expected")
			return 2
		}
		options.Entry = argument
	}
	if options.Entry == "" {
		fmt.Fprint(errorOutput, usage)
		return 2
	}
	if versionCode != "" {
		code, err := strconv.Atoi(versionCode)
		if err != nil || code < 1 || code > 2100000000 {
			fmt.Fprintln(errorOutput, "ahdcode package: --version-code must be a whole number from 1 to 2100000000")
			return 2
		}
		options.VersionCode = code
	}
	if options.InProcess && options.Web {
		fmt.Fprintln(errorOutput, "ahdcode package: --inprocess cannot be combined with --web")
		return 2
	}
	if options.PWA && !options.Web {
		fmt.Fprintln(errorOutput, "ahdcode package: --pwa requires --web")
		return 2
	}
	result := packaging.Package(options)
	reportTo(errorOutput, build.Result{Diagnostics: result.Diagnostics, Files: result.Files})
	if result.Application == "" {
		return 1
	}
	fmt.Fprintf(outputWriter, "packaged %s for %s\n", result.Application, result.Target)
	if result.Archive != "" {
		fmt.Fprintf(outputWriter, "archive %s\n", result.Archive)
	}
	helpers := "none"
	if len(result.Helpers) > 0 {
		helpers = strings.Join(result.Helpers, ", ")
	}
	fmt.Fprintf(outputWriter, "helpers %s\n", helpers)
	return 0
}

func runRun(arguments []string, input io.Reader, output, errorOutput io.Writer) int {
	if len(arguments) == 0 {
		fmt.Fprint(errorOutput, usage)
		return 2
	}
	if strings.HasPrefix(arguments[0], "-") {
		fmt.Fprintf(errorOutput, "ahdcode run: unknown flag %q\n", arguments[0])
		return 2
	}
	entry := arguments[0]
	programArguments := arguments[1:]
	if len(programArguments) > 0 && programArguments[0] == "--" {
		programArguments = programArguments[1:]
	}

	// While this application runs, a sibling app.run descriptor names it so
	// `ahdcode kill app.run` can stop it later. The descriptor points at this
	// process's loopback control channel rather than granting authority over a
	// process id; see runcontrol.go.
	runFile := runFileFor(entry)
	if err := claimRunFile(runFile); err != nil {
		fmt.Fprintf(errorOutput, "ahdcode run: %v\n", err)
		return 1
	}
	control, err := startRunControlServer()
	if err != nil {
		fmt.Fprintf(errorOutput, "ahdcode run: could not start the run control channel: %v\n", err)
		return 1
	}
	defer control.close()
	defer removeOwnRunDescriptor(runFile, control.port())

	stopSignals := make(chan os.Signal, 1)
	signal.Notify(stopSignals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stopSignals)
	go func() {
		for range stopSignals {
			// Ctrl-C would otherwise end this process without cleanup; the
			// child receives the same terminal signal and exits on its own.
			removeOwnRunDescriptor(runFile, control.port())
		}
	}()

	code, result := build.RunProgramObserved(entry, programArguments, input, output, errorOutput, func(process *os.Process) {
		// The supervisor owns this process; it is the only thing that will
		// ever terminate it.
		control.attach(process)
		// The descriptor is written only once the control channel is ready,
		// so a descriptor never names an endpoint that cannot answer.
		if err := startRunDescriptor(runFile, entry, process.Pid, control.port(), control.token); err != nil {
			fmt.Fprintf(errorOutput, "ahdcode run: could not write the run file: %v\n", err)
			return
		}
		control.ownDescriptor(runFile)
	})
	reportTo(errorOutput, result)
	return code
}

// runKill stops the application named by one AhdCode run descriptor.
//
// It never signals the pid recorded in the file. A descriptor only locates the
// live supervisor: kill authenticates to that supervisor's loopback control
// channel, and the supervisor terminates the child it actually owns. A forged
// descriptor naming an unrelated process therefore stops nothing, and a
// recycled pid is harmless.
func runKill(arguments []string, output, errorOutput io.Writer) int {
	force := false
	target := ""
	for _, argument := range arguments {
		switch {
		case argument == "--force":
			force = true
		case strings.HasPrefix(argument, "-"):
			fmt.Fprintf(errorOutput, "ahdcode kill: unknown flag %q\n", argument)
			return 2
		case target == "":
			target = argument
		default:
			fmt.Fprintln(errorOutput, "ahdcode kill: exactly one run file is expected")
			return 2
		}
	}
	if target == "" {
		fmt.Fprintln(errorOutput, "ahdcode kill: a run file is required, as in: ahdcode kill app.run")
		return 2
	}

	// A .dev target owns two processes (the controller and its current
	// child), not one, so it is handled by its own path -- see
	// killDevSession in runstop.go. Everything below this point is
	// unmodified existing .run handling.
	if strings.HasSuffix(target, devDescriptorSuffix) {
		return killDevSession(target, output, errorOutput)
	}

	descriptor, err := readRunDescriptor(target)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(errorOutput, "ahdcode kill: no run file at %s\n", target)
			return 1
		}
		fmt.Fprintf(errorOutput, "ahdcode kill: %s is not a usable AhdCode run file (%v); no process was stopped\n", target, err)
		return 1
	}

	action := runControlStop
	if force {
		action = runControlForceStop
	}
	if err := requestRunControl(descriptor.ControlPort, descriptor.ControlToken, action); err != nil {
		if errors.Is(err, errRunControlUnreachable) {
			// Nothing answered for this descriptor, so there is no AhdCode
			// application here to stop. The recorded pid is deliberately left
			// alone: it may belong to something else entirely.
			if removeErr := os.Remove(target); removeErr != nil {
				fmt.Fprintf(errorOutput, "ahdcode kill: the application is not running, but the stale run file could not be removed: %v\n", removeErr)
				return 1
			}
			fmt.Fprintf(output, "AhdCode application is not running; removed the stale run file %s (no process was signalled)\n", target)
			return 0
		}
		fmt.Fprintf(errorOutput, "ahdcode kill: %v; no process was stopped\n", err)
		return 1
	}

	// The supervisor stopped its child and removes its own descriptor as it
	// exits; wait briefly for that, then clean up the file we authenticated
	// against if the supervisor did not get to it.
	for attempt := 0; attempt < 50; attempt++ {
		if _, statErr := os.Stat(target); os.IsNotExist(statErr) {
			fmt.Fprintf(output, "Stopped the AhdCode application (pid %d) and removed %s\n", descriptor.PID, target)
			return 0
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(errorOutput, "ahdcode kill: stopped the application but could not remove %s: %v\n", target, err)
		return 1
	}
	fmt.Fprintf(output, "Stopped the AhdCode application (pid %d) and removed %s\n", descriptor.PID, target)
	return 0
}

// runLSP starts the AhdCode language server over stdio. It contains no
// language-server semantic implementation of its own -- internal/lsp owns
// the protocol, and internal/analysis owns the compiler-backed diagnostics
// and hover facts it serves; this function only wires them to the process's
// standard streams. output must never receive anything except LSP
// Content-Length-framed protocol bytes, so unlike every other subcommand
// here, nothing is ever written to it directly from this function -- not a
// version banner, not a usage message, nothing.
//
// "--stdio" is accepted and ignored: it is not an AhdCode-invented flag but
// the argument real LSP client libraries (e.g. vscode-languageclient's Node
// transport) unconditionally append when they launch a server configured
// for stdio transport, to select that transport among several a server
// might support. ahdcode lsp only ever speaks stdio, so the flag is a no-op
// here, but rejecting it -- as an arbitrary unrecognized argument would be
// -- breaks every real editor integration outright. Anything else is still
// rejected clearly.
func runLSP(arguments []string, input io.Reader, output, errorOutput io.Writer) int {
	for _, argument := range arguments {
		if argument != "--stdio" {
			fmt.Fprintf(errorOutput, "ahdcode lsp: unexpected argument %q\n", argument)
			return 2
		}
	}
	server := lsp.NewServer(errorOutput)
	if err := server.Run(input, output); err != nil {
		fmt.Fprintf(errorOutput, "ahdcode lsp: %v\n", err)
		return 1
	}
	return 0
}

func report(result build.Result) {
	reportTo(os.Stderr, result)
}

func reportTo(writer io.Writer, result build.Result) {
	for _, item := range result.Diagnostics {
		fmt.Fprintln(writer, format(item, result.Files))
	}
}

func format(item diagnostics.Diagnostic, files map[source.FileID]source.File) string {
	return diagnostics.Render(item, files)
}

func runFormat(arguments []string, output, errorOutput io.Writer) int {
	check := false
	var targets []string
	for _, argument := range arguments {
		switch argument {
		case "--check":
			check = true
		default:
			if strings.HasPrefix(argument, "-") {
				fmt.Fprintf(errorOutput, "ahdcode format: unknown flag %q\n", argument)
				return 2
			}
			targets = append(targets, argument)
		}
	}
	if len(targets) == 0 {
		fmt.Fprintln(errorOutput, "ahdcode format: a source file or a folder is required")
		return 2
	}
	// Every target is formatted even after one fails, so a single run lists
	// every file that needs attention.
	status := 0
	for _, target := range targets {
		paths, err := formatTargets(target)
		if err != nil {
			fmt.Fprintf(errorOutput, "ahdcode format: could not read %s: %v\n", target, err)
			status = 1
			continue
		}
		for _, path := range paths {
			if formatFile(path, check, errorOutput) != 0 {
				status = 1
			}
		}
	}
	return status
}

// formatTargets expands one command-line target: a file stands for itself and
// a folder for every .ahd file below it, in a stable order. Hidden folders
// hold tool state rather than sources and are skipped.
func formatTargets(target string) ([]string, error) {
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{target}, nil
	}
	var paths []string
	err = filepath.WalkDir(target, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != target && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), ".ahd") {
			paths = append(paths, path)
		}
		return nil
	})
	return paths, err
}

func formatFile(path string, check bool, errorOutput io.Writer) int {
	content, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(errorOutput, "ahdcode format: could not read %s: %v\n", path, err)
		return 1
	}
	file := source.NewFile(1, path, string(content))
	formatted := formatter.Format(file)
	if formatted.HasErrors() {
		for _, item := range formatted.Diagnostics {
			fmt.Fprintln(errorOutput, diagnostics.Render(item, map[source.FileID]source.File{1: file}))
		}
		return 1
	}
	if formatted.Text == string(content) {
		return 0
	}
	if check {
		fmt.Fprintf(errorOutput, "%s is not canonically formatted\n", path)
		return 1
	}
	if err := writeAtomic(path, []byte(formatted.Text)); err != nil {
		fmt.Fprintf(errorOutput, "ahdcode format: could not update %s: %v\n", path, err)
		return 1
	}
	return 0
}

func writeAtomic(path string, content []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".ahdcode-format-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	cleanup := func() { _ = os.Remove(temporaryPath) }
	defer cleanup()
	if err := temporary.Chmod(info.Mode().Perm()); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}
