// Command ahdsqlite is the bundled SQLite helper behind the SQLite standard
// module. It runs the pure-Go engine in internal/sqliteengine as a separate
// process, so generated AhdCode programs stay stdlib-only: the program writes
// one JSON request per line to standard input and reads one JSON response
// per line from standard output. A program built with --inprocess runs the
// same engine without this helper.
package main

import (
	"fmt"
	"os"

	"ahdcode/internal/sqliteengine"
)

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: ahdsqlite (reads JSON requests from standard input)")
		os.Exit(2)
	}
	sqliteengine.Serve(os.Stdin, os.Stdout)
}
