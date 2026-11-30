package ahdruntime

import (
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ahdcode/internal/sqliteengine"
)

// These tests drive the runtime client against the linked engine directly,
// so `go test -race` covers the in-process transport: the pipes, the engine
// goroutine, the exit close, and engine failure. CI's targeted race job runs
// this package under -race.

// useInProcessSQLite points the process-wide client at serve for one test
// and restores an unconnected client afterwards.
func useInProcessSQLite(t *testing.T, serve func(io.Reader, io.Writer)) {
	t.Helper()
	release := func() {
		session := &ahdSQLiteSession
		session.mutex.Lock()
		if session.stdin != nil {
			_ = session.stdin.Close()
		}
		if session.command != nil {
			_ = session.command.Wait()
		}
		done := session.engineDone
		session.command, session.stdin, session.encoder, session.decoder = nil, nil, nil, nil
		session.failure, session.engineDone = nil, nil
		session.mutex.Unlock()
		if done != nil {
			<-done
		}
	}
	release()
	ahdSQLiteInProcess = serve
	t.Cleanup(func() {
		release()
		ahdSQLiteInProcess = nil
	})
}

func TestSQLiteInProcessConcurrentCallsAreSerialized(t *testing.T) {
	useInProcessSQLite(t, sqliteengine.Serve)
	handle, err := SQLiteOpen(filepath.Join(t.TempDir(), "race.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SQLiteExecute(handle, "CREATE TABLE t (worker INTEGER, n INTEGER)", nil); err != nil {
		t.Fatal(err)
	}
	const workers, rows = 8, 40
	var group sync.WaitGroup
	failures := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		group.Add(1)
		go func(worker int) {
			defer group.Done()
			for n := 0; n < rows; n++ {
				if _, err := SQLiteExecute(handle, "INSERT INTO t VALUES (?, ?)", []string{SQLiteFromInt(int64(worker)), SQLiteFromInt(int64(n))}); err != nil {
					failures <- err
					return
				}
				if _, _, err := SQLiteQuery(handle, "SELECT COUNT(*) FROM t WHERE worker = ?", []string{SQLiteFromInt(int64(worker))}); err != nil {
					failures <- err
					return
				}
			}
		}(worker)
	}
	group.Wait()
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	_, values, err := SQLiteQuery(handle, "SELECT COUNT(*), SUM(n) FROM t", nil)
	if err != nil {
		t.Fatal(err)
	}
	count, _ := SQLiteValueInt(values[0][0])
	sum, _ := SQLiteValueInt(values[0][1])
	if count != workers*rows || sum != workers*rows*(rows-1)/2 {
		t.Fatalf("count %d sum %d, want %d and %d", count, sum, workers*rows, workers*rows*(rows-1)/2)
	}
	if err := SQLiteClose(handle); err != nil {
		t.Fatal(err)
	}
}

// Closing at exit while other goroutines are mid-call never hangs or
// panics: each call either completes or reports the closed session.
func TestSQLiteInProcessExitCloseRacesInFlightCalls(t *testing.T) {
	useInProcessSQLite(t, sqliteengine.Serve)
	handle, err := SQLiteOpen(filepath.Join(t.TempDir(), "exit.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SQLiteExecute(handle, "CREATE TABLE t (x INTEGER)", nil); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for worker := 0; worker < 6; worker++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for {
				_, err := SQLiteExecute(handle, "INSERT INTO t VALUES (1)", nil)
				if err != nil {
					if !strings.Contains(err.Error(), "exiting") && !strings.Contains(err.Error(), "in-process SQLite engine") {
						t.Errorf("unexpected failure: %v", err)
					}
					return
				}
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	closed := make(chan struct{})
	go func() {
		ahdSQLiteCloseInProcess()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * ahdSQLiteEngineCloseWait):
		t.Fatal("closing the engine hung")
	}
	group.Wait()
}

// An engine that stops (here: panics) is a permanent, reported failure, the
// same contract as a helper process that died, and never crashes the
// program.
func TestSQLiteInProcessEnginePanicIsAPermanentFailure(t *testing.T) {
	useInProcessSQLite(t, func(input io.Reader, output io.Writer) {
		buffer := make([]byte, 1)
		_, _ = input.Read(buffer)
		panic("engine defect")
	})
	_, first := SQLiteOpen(filepath.Join(t.TempDir(), "panic.db"))
	if first == nil || !strings.Contains(first.Error(), "in-process SQLite engine") {
		t.Fatalf("first call: %v", first)
	}
	_, second := SQLiteOpen(filepath.Join(t.TempDir(), "again.db"))
	if second == nil || second.Error() != first.Error() {
		t.Fatalf("second call %v, want the same permanent failure %v", second, first)
	}
	if !ahdSQLiteHelperFailed() {
		t.Fatal("the client does not report the failure")
	}
}

// The engine's transaction semantics survive the in-process transport: a
// rolled-back write is gone and a committed one stays, on the same handle.
func TestSQLiteInProcessTransactionsRollBack(t *testing.T) {
	useInProcessSQLite(t, sqliteengine.Serve)
	handle, err := SQLiteOpen(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	steps := []func() error{
		func() error { _, err := SQLiteExecute(handle, "CREATE TABLE t (x INTEGER)", nil); return err },
		func() error { return SQLiteBegin(handle) },
		func() error { _, err := SQLiteExecute(handle, "INSERT INTO t VALUES (1)", nil); return err },
		func() error { return SQLiteRollback(handle) },
		func() error { return SQLiteBegin(handle) },
		func() error { _, err := SQLiteExecute(handle, "INSERT INTO t VALUES (2)", nil); return err },
		func() error { return SQLiteCommit(handle) },
	}
	for index, step := range steps {
		if err := step(); err != nil {
			t.Fatalf("step %d: %v", index, err)
		}
	}
	_, values, err := SQLiteQuery(handle, "SELECT group_concat(x) FROM t", nil)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := SQLiteValueString(values[0][0]); text != "2" {
		t.Fatalf("rows %q, want only the committed 2", text)
	}
	if err := SQLiteCommit(handle); err == nil {
		t.Fatal("commit without a transaction must fail")
	} else if errors.Is(err, io.EOF) {
		t.Fatalf("transport failure instead of a SQLite error: %v", err)
	}
}
