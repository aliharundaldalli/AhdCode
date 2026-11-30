package ahdruntime

// The SQLite standard module's runtime client. This file is also emitted
// verbatim into native programs (with only its package clause rewritten), so
// it intentionally depends on the Go standard library and the sibling AhdCode
// runtime only. The SQLite engine itself lives in the bundled ahdsqlite
// helper, which this client drives over a long-lived JSON session, the same
// way the Numeric and Plot modules delegate to ahdnumeric and ahdplot.
//
// A program built with `ahdcode build --inprocess` links that same engine
// (internal/sqliteengine) and sets ahdSQLiteInProcess. The client then speaks
// the identical JSON session over in-memory pipes and never starts a process,
// which is what mobile platforms require.
//
// Every AhdCode Database is one logical SQLite connection inside that helper,
// addressed by a handle. A SQLiteValue is one storage-class value encoded as
// canonical text: a kind byte ('N', 'I', 'R', or 'S') followed by the payload.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// AhdSQLiteRuntimeHint is the installation directory recorded at build time
// for programs that use SQLite, mirroring AhdNumericRuntimeHint.
var AhdSQLiteRuntimeHint string

// The wire types intentionally mirror internal/sqliteproto. This runtime is
// copied into dependency-free generated workspaces, so it cannot import that
// package directly.
type ahdSQLiteValue struct {
	Kind   string  `json:"kind"`
	Int    int64   `json:"int,omitempty"`
	Real   float64 `json:"real,omitempty"`
	String string  `json:"string,omitempty"`
}

type ahdSQLiteRequest struct {
	Operation               string           `json:"operation"`
	Database                int64            `json:"database,omitempty"`
	Path                    string           `json:"path,omitempty"`
	ReadOnly                bool             `json:"readOnly,omitempty"`
	BusyTimeoutMilliseconds int64            `json:"busyTimeoutMilliseconds,omitempty"`
	SQL                     string           `json:"sql,omitempty"`
	Parameters              []ahdSQLiteValue `json:"parameters,omitempty"`
}

type ahdSQLiteResponse struct {
	Error    string             `json:"error,omitempty"`
	Database int64              `json:"database,omitempty"`
	Changed  int64              `json:"changed,omitempty"`
	RowID    int64              `json:"rowId,omitempty"`
	Columns  []string           `json:"columns,omitempty"`
	Rows     [][]ahdSQLiteValue `json:"rows,omitempty"`
}

const (
	ahdSQLiteKindNull   = "Null"
	ahdSQLiteKindInt    = "Int"
	ahdSQLiteKindReal   = "Real"
	ahdSQLiteKindString = "String"
)

// ahdSQLiteHelper is the one helper process of this program. It starts on the
// first SQLite.open and exits when this process closes its input.
type ahdSQLiteHelper struct {
	mutex   sync.Mutex
	command *exec.Cmd
	stdin   io.WriteCloser
	encoder *json.Encoder
	decoder *json.Decoder
	failure error
	// engineDone is closed when the in-process engine's session has ended
	// and closed every connection; nil for a helper process.
	engineDone chan struct{}
}

var ahdSQLiteSession ahdSQLiteHelper

// ahdSQLiteInProcess is the SQLite engine's Serve function when the engine is
// linked into this program (`ahdcode build --inprocess`), and nil otherwise.
var ahdSQLiteInProcess func(input io.Reader, output io.Writer)

// ahdSQLiteTerminating is set once a signal is ending the program. From then
// on a SQLite call that finds the engine gone waits for the signal instead of
// raising SQLiteError: the program is being terminated, not failing, and no
// further program code should run against a half-closed engine.
var ahdSQLiteTerminating atomic.Bool

// ahdSQLiteEngineCloseWait bounds how long program exit waits for the
// in-process engine to close its connections.
const ahdSQLiteEngineCloseWait = 10 * time.Second

func init() { AhdOnExit(ahdSQLiteCloseInProcess) }

func ahdSQLiteDiscoverRuntime() (string, error) {
	name := "ahdsqlite"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if AhdPackagedApplication {
		if path, ok := ahdPackagedHelper(name); ok {
			return path, nil
		}
		return "", errors.New("the SQLite helper (ahdsqlite) is missing from this application")
	}
	var candidates []string
	if custom := os.Getenv("AHDCODE_SQLITE_RUNTIME"); custom != "" {
		candidates = append(candidates, custom, filepath.Join(custom, name))
	}
	if AhdSQLiteRuntimeHint != "" {
		candidates = append(candidates, filepath.Join(AhdSQLiteRuntimeHint, name))
	}
	if executable, err := os.Executable(); err == nil {
		bin := filepath.Dir(executable)
		candidates = append(candidates,
			filepath.Join(bin, name),
			filepath.Join(bin, "..", "libexec", "ahdcode", name),
		)
	}
	seen := make(map[string]bool)
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		candidate = filepath.Clean(candidate)
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate, nil
		}
	}
	return "", errors.New("the SQLite helper (ahdsqlite) was not found; set AHDCODE_SQLITE_RUNTIME or reinstall AhdCode with the bundled SQLite helper")
}

// startInProcess connects the client to the linked engine through two
// in-memory pipes. The engine runs on its own goroutine for the life of the
// program, exactly as the helper process would. If the engine ever stops, both
// pipes close and the client reports the same permanent failure a dead helper
// produces, instead of hanging or taking the program down.
func (helper *ahdSQLiteHelper) startInProcess(serve func(io.Reader, io.Writer)) {
	requestReader, requestWriter := io.Pipe()
	responseReader, responseWriter := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			stopped := errors.New("the in-process SQLite engine stopped")
			if recovered := recover(); recovered != nil {
				stopped = fmt.Errorf("the in-process SQLite engine failed: %v", recovered)
			}
			_ = requestReader.CloseWithError(stopped)
			_ = responseWriter.CloseWithError(stopped)
		}()
		serve(requestReader, responseWriter)
	}()
	helper.engineDone = done
	helper.stdin = requestWriter
	ahdSQLiteWatchSignals(requestWriter, done)
	helper.encoder = json.NewEncoder(requestWriter)
	helper.encoder.SetEscapeHTML(false)
	helper.decoder = json.NewDecoder(bufio.NewReader(responseReader))
}

// ahdSQLiteCloseInProcess ends the in-process engine's session at program
// exit, so every connection is closed (and an open transaction rolled back)
// before the process ends. That is what the helper does when the program's
// end closes its input. A helper process needs nothing here.
func ahdSQLiteCloseInProcess() {
	helper := &ahdSQLiteSession
	helper.mutex.Lock()
	done := helper.engineDone
	if done != nil && helper.stdin != nil {
		_ = helper.stdin.Close()
		helper.stdin = nil
		if helper.failure == nil {
			helper.failure = errors.New("the program is exiting; its SQLite connections are closed")
		}
	}
	helper.mutex.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(ahdSQLiteEngineCloseWait):
	}
}

// ahdSQLiteWatchSignals closes the in-process engine when the program is
// interrupted (Ctrl+C) or terminated (`ahdcode stop` sends SIGTERM), then
// lets the same signal end the process exactly as it would have. In helper
// mode the helper process does this on its own when its input closes; a
// linked engine needs the program to do it. Only programs that opened a
// Database install this, and only once.
//
// The handler never takes the session mutex: a statement waiting on a lock
// may hold it for the whole busy timeout. Closing the request pipe is safe
// from any goroutine; the engine closes every connection once it sees the
// end of its input, and the wait is bounded.
func ahdSQLiteWatchSignals(input *io.PipeWriter, done <-chan struct{}) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		received := <-signals
		ahdSQLiteTerminating.Store(true)
		_ = input.Close()
		select {
		case <-done:
		case <-time.After(ahdSQLiteEngineCloseWait):
		}
		// Reset, not Stop: only Reset restores the signal's default action.
		signal.Reset(os.Interrupt, syscall.SIGTERM)
		if self, err := os.FindProcess(os.Getpid()); err == nil && self.Signal(received) == nil {
			// The default action of the re-sent signal ends the process.
			time.Sleep(ahdSQLiteEngineCloseWait)
		}
		os.Exit(1)
	}()
}

func (helper *ahdSQLiteHelper) start() error {
	if ahdSQLiteInProcess != nil {
		helper.startInProcess(ahdSQLiteInProcess)
		return nil
	}
	path, err := ahdSQLiteDiscoverRuntime()
	if err != nil {
		return err
	}
	command := exec.Command(path)
	command.Stderr = os.Stderr
	stdin, err := command.StdinPipe()
	if err != nil {
		return fmt.Errorf("could not start the SQLite helper: %v", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return fmt.Errorf("could not start the SQLite helper: %v", err)
	}
	if err := command.Start(); err != nil {
		return fmt.Errorf("could not start the SQLite helper: %v", err)
	}
	helper.command = command
	helper.stdin = stdin
	helper.encoder = json.NewEncoder(stdin)
	helper.encoder.SetEscapeHTML(false)
	helper.decoder = json.NewDecoder(bufio.NewReader(stdout))
	return nil
}

// call sends one request and waits for its response. A transport failure is
// permanent: the helper owned every open connection, so no later request can
// succeed, and each one reports the same error instead of hanging.
func (helper *ahdSQLiteHelper) call(request ahdSQLiteRequest) (ahdSQLiteResponse, error) {
	helper.mutex.Lock()
	defer helper.mutex.Unlock()
	if helper.failure != nil {
		return ahdSQLiteResponse{}, helper.failure
	}
	// The session is connected exactly when it has an encoder: a helper
	// process or the linked engine. Tests that release a helper clear it.
	if helper.encoder == nil {
		if err := helper.start(); err != nil {
			return ahdSQLiteResponse{}, err
		}
	}
	if err := helper.encoder.Encode(request); err != nil {
		ahdSQLiteAwaitTermination()
		helper.failure = errors.New(helper.name() + " stopped accepting requests: " + err.Error())
		return ahdSQLiteResponse{}, helper.failure
	}
	var response ahdSQLiteResponse
	if err := helper.decoder.Decode(&response); err != nil {
		ahdSQLiteAwaitTermination()
		helper.failure = errors.New(helper.name() + " exited unexpectedly; every Database it held is lost")
		return ahdSQLiteResponse{}, helper.failure
	}
	if response.Error != "" {
		return ahdSQLiteResponse{}, errors.New(response.Error)
	}
	return response, nil
}

// ahdSQLiteAwaitTermination blocks the calling goroutine for good once a
// signal is ending the program; otherwise it returns at once.
func ahdSQLiteAwaitTermination() {
	if ahdSQLiteTerminating.Load() {
		select {}
	}
}

// name is how failures refer to the engine.
func (helper *ahdSQLiteHelper) name() string {
	if helper.engineDone != nil {
		return "the in-process SQLite engine"
	}
	return "the SQLite helper (ahdsqlite)"
}

func ahdSQLiteHelperFailed() bool {
	ahdSQLiteSession.mutex.Lock()
	defer ahdSQLiteSession.mutex.Unlock()
	return ahdSQLiteSession.failure != nil
}

// ---------------------------------------------------------------------------
// SQLiteValue encoding
// ---------------------------------------------------------------------------

// SQLiteNullValue encodes SQL NULL. It is a SQLiteValue of kind Null, never
// an AhdCode null, so query rows stay structurally Pair<String, SQLiteValue>.
func SQLiteNullValue() string { return "N" }

func SQLiteFromInt(value int64) string { return "I" + strconv.FormatInt(value, 10) }

// SQLiteFromReal rejects NaN and infinities: an AhdCode Real is always finite.
func SQLiteFromReal(value float64) (string, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "", errors.New("SQLite Real value must be finite")
	}
	return "R" + strconv.FormatFloat(value, 'g', -1, 64), nil
}

func SQLiteFromString(value string) string { return "S" + value }

func sqliteDecodeValue(text string) (ahdSQLiteValue, error) {
	if text == "" {
		return ahdSQLiteValue{}, errors.New("SQLiteValue storage is corrupted")
	}
	payload := text[1:]
	switch text[0] {
	case 'N':
		return ahdSQLiteValue{Kind: ahdSQLiteKindNull}, nil
	case 'I':
		value, err := strconv.ParseInt(payload, 10, 64)
		if err != nil {
			return ahdSQLiteValue{}, errors.New("SQLiteValue storage is corrupted")
		}
		return ahdSQLiteValue{Kind: ahdSQLiteKindInt, Int: value}, nil
	case 'R':
		value, err := strconv.ParseFloat(payload, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return ahdSQLiteValue{}, errors.New("SQLiteValue storage is corrupted")
		}
		return ahdSQLiteValue{Kind: ahdSQLiteKindReal, Real: value}, nil
	case 'S':
		return ahdSQLiteValue{Kind: ahdSQLiteKindString, String: payload}, nil
	}
	return ahdSQLiteValue{}, errors.New("SQLiteValue storage is corrupted")
}

func sqliteEncodeValue(value ahdSQLiteValue) (string, error) {
	switch value.Kind {
	case ahdSQLiteKindNull:
		return SQLiteNullValue(), nil
	case ahdSQLiteKindInt:
		return SQLiteFromInt(value.Int), nil
	case ahdSQLiteKindReal:
		return SQLiteFromReal(value.Real)
	case ahdSQLiteKindString:
		return SQLiteFromString(value.String), nil
	}
	return "", fmt.Errorf("the SQLite helper returned an unsupported value kind %q", value.Kind)
}

func SQLiteValueKind(text string) (string, error) {
	value, err := sqliteDecodeValue(text)
	return value.Kind, err
}

func SQLiteValueIsNull(text string) (bool, error) {
	value, err := sqliteDecodeValue(text)
	return value.Kind == ahdSQLiteKindNull, err
}

// SQLiteValueInt requires kind Int. A String is never parsed and a Real is
// never truncated: the programmer converts explicitly if that is the intent.
func SQLiteValueInt(text string) (int64, error) {
	value, err := sqliteDecodeValue(text)
	if err != nil {
		return 0, err
	}
	if value.Kind != ahdSQLiteKindInt {
		return 0, sqliteWrongKind("int()", ahdSQLiteKindInt, value.Kind)
	}
	return value.Int, nil
}

// SQLiteValueReal accepts kind Real, and kind Int widened exactly the way an
// AhdCode `Real := Int` assignment already widens. Strings are never parsed.
func SQLiteValueReal(text string) (float64, error) {
	value, err := sqliteDecodeValue(text)
	if err != nil {
		return 0, err
	}
	switch value.Kind {
	case ahdSQLiteKindReal:
		return value.Real, nil
	case ahdSQLiteKindInt:
		return float64(value.Int), nil
	}
	return 0, sqliteWrongKind("real()", "Real or Int", value.Kind)
}

// SQLiteValueString requires kind String. Numbers are never stringified.
func SQLiteValueString(text string) (string, error) {
	value, err := sqliteDecodeValue(text)
	if err != nil {
		return "", err
	}
	if value.Kind != ahdSQLiteKindString {
		return "", sqliteWrongKind("string()", ahdSQLiteKindString, value.Kind)
	}
	return value.String, nil
}

func sqliteWrongKind(accessor, expected, actual string) error {
	return fmt.Errorf("%s requires kind %s; this SQLiteValue has kind %s (check kind() first)", accessor, expected, actual)
}

// ---------------------------------------------------------------------------
// Database operations
// ---------------------------------------------------------------------------

func sqliteHandle(handle string) (int64, error) {
	value, err := strconv.ParseInt(handle, 10, 64)
	if err != nil || value <= 0 {
		return 0, errors.New("Database storage is corrupted")
	}
	return value, nil
}

func sqliteParameters(encoded []string) ([]ahdSQLiteValue, error) {
	parameters := make([]ahdSQLiteValue, len(encoded))
	for index, text := range encoded {
		value, err := sqliteDecodeValue(text)
		if err != nil {
			return nil, fmt.Errorf("parameter %d: %v", index+1, err)
		}
		parameters[index] = value
	}
	return parameters, nil
}

const ahdSQLiteMaxBusyTimeoutMilliseconds = 300000

// SQLiteOpenWithOptions opens a SQLite database with explicit read-only and
// busy-timeout policies. It uses a dedicated helper operation so an older
// ahdsqlite helper fails explicitly instead of silently ignoring options.
func SQLiteOpenWithOptions(path string, readOnly bool, busyTimeoutMilliseconds int64) (string, error) {
	if path == "" {
		return "", errors.New("the database path is empty; use \":memory:\" or a file path")
	}
	if readOnly && path == ":memory:" {
		return "", errors.New("SQLite.openWithOptions cannot open \":memory:\" in read-only mode")
	}
	if busyTimeoutMilliseconds < 0 || busyTimeoutMilliseconds > ahdSQLiteMaxBusyTimeoutMilliseconds {
		return "", fmt.Errorf("SQLite.openWithOptions busyTimeoutMilliseconds must be between 0 and %d", ahdSQLiteMaxBusyTimeoutMilliseconds)
	}
	if path != ":memory:" {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", fmt.Errorf("could not resolve the database path %q: %v", path, err)
		}
		path = absolute
	}
	response, err := ahdSQLiteSession.call(ahdSQLiteRequest{
		Operation:               "openWithOptions",
		Path:                    path,
		ReadOnly:                readOnly,
		BusyTimeoutMilliseconds: busyTimeoutMilliseconds,
	})
	if err != nil {
		if strings.Contains(err.Error(), `unknown SQLite helper operation "openWithOptions"`) ||
			strings.Contains(err.Error(), "unknown Database handle") {
			return "", errors.New("the SQLite helper (ahdsqlite) does not support SQLite.openWithOptions; rebuild or update the bundled ahdsqlite helper")
		}
		return "", err
	}
	if response.Database <= 0 {
		return "", errors.New("the SQLite helper returned an invalid Database handle")
	}
	return strconv.FormatInt(response.Database, 10), nil
}

// SQLiteOpen opens (creating when absent) the database file at path, or a
// private in-memory database for ":memory:". A relative path is resolved
// against the current working directory once, here, so the helper never
// depends on its own working directory. Parent directories are not created.
func SQLiteOpen(path string) (string, error) {
	if path == "" {
		return "", errors.New("the database path is empty; use \":memory:\" or a file path")
	}
	if path != ":memory:" {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", fmt.Errorf("could not resolve the database path %q: %v", path, err)
		}
		path = absolute
	}
	response, err := ahdSQLiteSession.call(ahdSQLiteRequest{Operation: "open", Path: path})
	if err != nil {
		return "", err
	}
	if response.Database <= 0 {
		return "", errors.New("the SQLite helper returned an invalid Database handle")
	}
	return strconv.FormatInt(response.Database, 10), nil
}

func sqliteSimple(operation, handle string) (ahdSQLiteResponse, error) {
	database, err := sqliteHandle(handle)
	if err != nil {
		return ahdSQLiteResponse{}, err
	}
	return ahdSQLiteSession.call(ahdSQLiteRequest{Operation: operation, Database: database})
}

func sqliteStatement(operation, handle, sql string, parameters []string) (ahdSQLiteResponse, error) {
	database, err := sqliteHandle(handle)
	if err != nil {
		return ahdSQLiteResponse{}, err
	}
	values, err := sqliteParameters(parameters)
	if err != nil {
		return ahdSQLiteResponse{}, err
	}
	return ahdSQLiteSession.call(ahdSQLiteRequest{Operation: operation, Database: database, SQL: sql, Parameters: values})
}

// SQLiteExecute runs one statement with real SQLite parameter binding and
// reports how many rows it changed. The SQL text is passed to SQLite
// unchanged; parameters travel separately and are never spliced into it.
func SQLiteExecute(handle, sql string, parameters []string) (int64, error) {
	response, err := sqliteStatement("execute", handle, sql, parameters)
	if err != nil {
		return 0, err
	}
	return response.Changed, nil
}

// SQLiteQuery runs one statement and returns the result column labels in
// result order and every row's values, each encoded as SQLiteValue text.
func SQLiteQuery(handle, sql string, parameters []string) ([]string, [][]string, error) {
	response, err := sqliteStatement("query", handle, sql, parameters)
	if err != nil {
		return nil, nil, err
	}
	columns := response.Columns
	if columns == nil {
		columns = []string{}
	}
	rows := make([][]string, len(response.Rows))
	for rowIndex, row := range response.Rows {
		if len(row) != len(columns) {
			return nil, nil, errors.New("the SQLite helper returned a row that does not match its columns")
		}
		encoded := make([]string, len(row))
		for index, value := range row {
			text, err := sqliteEncodeValue(value)
			if err != nil {
				return nil, nil, err
			}
			encoded[index] = text
		}
		rows[rowIndex] = encoded
	}
	return columns, rows, nil
}

// SQLiteLastInsertID is SQLite's connection-local last_insert_rowid().
func SQLiteLastInsertID(handle string) (int64, error) {
	response, err := sqliteSimple("lastInsertId", handle)
	if err != nil {
		return 0, err
	}
	return response.RowID, nil
}

func SQLiteBegin(handle string) error {
	_, err := sqliteSimple("begin", handle)
	return err
}

func SQLiteCommit(handle string) error {
	_, err := sqliteSimple("commit", handle)
	return err
}

func SQLiteRollback(handle string) error {
	_, err := sqliteSimple("rollback", handle)
	return err
}

// SQLiteBackup writes a consistent snapshot of the open Database to path
// with SQLite's online backup API (never a file copy), so it is correct while
// the database is in use, including in WAL mode. path must not exist yet; the
// snapshot is published there only after it passed PRAGMA integrity_check,
// so a failure never leaves a valid-looking partial backup. A relative path is
// resolved against the current working directory here, once.
func SQLiteBackup(handle, path string) error {
	if path == "" {
		return errors.New("the backup path is empty")
	}
	if path == ":memory:" {
		return errors.New("the backup path must be a file path, not \":memory:\"")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("could not resolve the backup path %q: %v", path, err)
	}
	database, err := sqliteHandle(handle)
	if err != nil {
		return err
	}
	_, err = ahdSQLiteSession.call(ahdSQLiteRequest{Operation: "backup", Database: database, Path: absolute})
	return err
}

// SQLiteClose releases the connection. Closing twice succeeds; closing while
// a transaction is active fails so nothing is ever committed or discarded
// implicitly.
func SQLiteClose(handle string) error {
	_, err := sqliteSimple("close", handle)
	return err
}

// ---------------------------------------------------------------------------
// Generated-program entry points: every failure becomes a catchable
// SQLiteError of the class the generated program passes in.
// ---------------------------------------------------------------------------

func ahdSQLiteRaise(class *AhdClass, err error) {
	if err != nil {
		AhdRaiseClass(class, strings.TrimSpace(err.Error()))
	}
}

func AhdSQLiteOpen(class *AhdClass, path string) string {
	handle, err := SQLiteOpen(path)
	ahdSQLiteRaise(class, err)
	return handle
}

func AhdSQLiteOpenWithOptions(class *AhdClass, path string, readOnly bool, busyTimeoutMilliseconds int64) string {
	handle, err := SQLiteOpenWithOptions(path, readOnly, busyTimeoutMilliseconds)
	ahdSQLiteRaise(class, err)
	return handle
}

func AhdSQLiteNullValue() string { return SQLiteNullValue() }

func AhdSQLiteFromInt(value int64) string { return SQLiteFromInt(value) }

func AhdSQLiteFromReal(class *AhdClass, value float64) string {
	text, err := SQLiteFromReal(value)
	ahdSQLiteRaise(class, err)
	return text
}

func AhdSQLiteFromString(value string) string { return SQLiteFromString(value) }

func AhdSQLiteValueKind(class *AhdClass, text string) string {
	kind, err := SQLiteValueKind(text)
	ahdSQLiteRaise(class, err)
	return kind
}

func AhdSQLiteValueIsNull(class *AhdClass, text string) bool {
	isNull, err := SQLiteValueIsNull(text)
	ahdSQLiteRaise(class, err)
	return isNull
}

func AhdSQLiteValueInt(class *AhdClass, text string) int64 {
	value, err := SQLiteValueInt(text)
	ahdSQLiteRaise(class, err)
	return value
}

func AhdSQLiteValueReal(class *AhdClass, text string) float64 {
	value, err := SQLiteValueReal(text)
	ahdSQLiteRaise(class, err)
	return value
}

func AhdSQLiteValueString(class *AhdClass, text string) string {
	value, err := SQLiteValueString(text)
	ahdSQLiteRaise(class, err)
	return value
}

func AhdSQLiteExecute(class *AhdClass, handle, sql string, parameters []string) int64 {
	changed, err := SQLiteExecute(handle, sql, parameters)
	ahdSQLiteRaise(class, err)
	return changed
}

func AhdSQLiteQuery(class *AhdClass, handle, sql string, parameters []string) ([]string, [][]string) {
	columns, rows, err := SQLiteQuery(handle, sql, parameters)
	ahdSQLiteRaise(class, err)
	return columns, rows
}

func AhdSQLiteLastInsertID(class *AhdClass, handle string) int64 {
	value, err := SQLiteLastInsertID(handle)
	ahdSQLiteRaise(class, err)
	return value
}

func AhdSQLiteBegin(class *AhdClass, handle string)    { ahdSQLiteRaise(class, SQLiteBegin(handle)) }
func AhdSQLiteCommit(class *AhdClass, handle string)   { ahdSQLiteRaise(class, SQLiteCommit(handle)) }
func AhdSQLiteRollback(class *AhdClass, handle string) { ahdSQLiteRaise(class, SQLiteRollback(handle)) }
func AhdSQLiteClose(class *AhdClass, handle string)    { ahdSQLiteRaise(class, SQLiteClose(handle)) }

func AhdSQLiteBackup(class *AhdClass, handle, path string) {
	ahdSQLiteRaise(class, SQLiteBackup(handle, path))
}
