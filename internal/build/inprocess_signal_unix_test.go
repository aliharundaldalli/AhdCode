//go:build unix

package build

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// `ahdcode stop` ends a program with SIGTERM. A linked engine must still
// close its connections first, as the helper does when the program dies,
// and the program must still end by that signal.
func TestSQLiteInProcessClosesConnectionsOnSIGTERM(t *testing.T) {
	mode := sqliteModes[1]
	executable := buildSQLiteProgramIn(t, mode, `bring SQLite
bring Time
from SQLite bring Database
db: Database := SQLite.open("signal.db")
db.execute("CREATE TABLE t (x INTEGER)")
db.execute("INSERT INTO t VALUES (1)")
db.begin()
db.execute("INSERT INTO t VALUES (2)")
Time.sleep(60000)
`)
	directory := t.TempDir()
	journal := filepath.Join(directory, "signal.db-journal")
	command := exec.Command(executable)
	command.Dir = directory
	var errorOutput strings.Builder
	command.Stderr = &errorOutput
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	// Autocommit statements create the journal for a moment too; wait
	// until it has stayed for a while, which only the open transaction
	// does while the program sleeps.
	deadline := time.Now().Add(30 * time.Second)
	since := time.Time{}
	for {
		if _, err := os.Stat(journal); err == nil {
			if since.IsZero() {
				since = time.Now()
			} else if time.Since(since) > 500*time.Millisecond {
				break
			}
		} else {
			since = time.Time{}
		}
		if time.Now().After(deadline) {
			_ = command.Process.Kill()
			t.Fatal("the open transaction never kept its rollback journal")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	err := command.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("the program did not end by a signal: %v", err)
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGTERM {
		t.Fatalf("exit status %v, want termination by SIGTERM; stderr %q", exit, errorOutput.String())
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatalf("the rollback journal is still present after SIGTERM: %v", err)
	}
	reader := buildSQLiteProgramIn(t, mode, `bring SQLite
from SQLite bring Database
db: Database := SQLite.open("signal.db")
write(db.query("SELECT COUNT(*) AS n FROM t")[0]["n"].int())
db.close()
`)
	if out, errorOutput, code := runIn(t, reader, directory); code != 0 || out != "1\n" {
		t.Fatalf("exit %d stdout %q stderr %q (the uncommitted row must be gone)", code, out, errorOutput)
	}
}
