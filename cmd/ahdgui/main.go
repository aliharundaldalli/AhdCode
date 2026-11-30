// Command ahdgui is the bundled window helper for AhdCode's GUI standard
// module. Each open Window runs one ahdgui process, so several Windows are
// several independent processes and the window library never manages more
// than one window per process.
//
// The helper is a separate executable and a separate Go module on purpose:
// the window library stays out of the compiler, out of the runtime embedded in
// every compiled AhdCode program, and out of the main module's dependency
// graph. It speaks only the line-based JSON protocol in protocol.go over
// standard input and output. It runs no shell command, evaluates nothing,
// reads no file or environment file, makes no network connection, and logs
// nothing it is given: TextInput contents are the program's data. The same
// executable also shows GUI's file and message dialogs (dialog.go), one
// dialog per process.
package main

import "os"

func main() {
	if code := serveStreams(os.Stdin, os.Stdout); code != 0 {
		os.Exit(code)
	}
}
