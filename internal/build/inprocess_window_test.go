package build

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// Real-window tests: the helper mode and the in-process window driver open
// real windows on an X display, receive real keyboard input through the
// XTEST extension (xdotool), and are compared by their output and by
// screenshots of the window contents (ImageMagick import). They run when
// AHDCODE_TEST_REAL_WINDOWS=1 and a display is set; CI runs them under Xvfb.
// Keyboard input is used throughout (Tab, typing, Space), so no test depends
// on widget coordinates.

func requireRealWindows(t *testing.T) {
	t.Helper()
	if os.Getenv("AHDCODE_TEST_REAL_WINDOWS") != "1" {
		t.Skip("set AHDCODE_TEST_REAL_WINDOWS=1 with a display to open real windows")
	}
	if os.Getenv("DISPLAY") == "" {
		t.Fatal("AHDCODE_TEST_REAL_WINDOWS=1 needs DISPLAY")
	}
	for _, tool := range []string{"xdotool", "import"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("AHDCODE_TEST_REAL_WINDOWS=1 needs %s: %v", tool, err)
		}
	}
}

// xtool runs one X client tool with a deadline. A stuck X client (ImageMagick
// import was seen to hang once while a GL window redrew) must fail the test,
// not stall the whole suite.
func xtool(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, name, args...)
	command.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
	output, err := command.Output()
	if ctx.Err() != nil {
		return output, fmt.Errorf("%s %v timed out", name, args)
	}
	if err != nil {
		// Name the command and keep its error output: in run 47230356337 a
		// screenshot failed with only "exit status 1".
		var stderr []byte
		if exit, ok := err.(*exec.ExitError); ok {
			stderr = exit.Stderr
		}
		return output, fmt.Errorf("%s %v: %w %s", name, args, err, strings.TrimSpace(string(stderr)))
	}
	return output, nil
}

// realWindowMu keeps real-window tests from sharing the display: each one
// drives the focused window with global key events.
var realWindowMu sync.Mutex

// liveProgram is a program running with real windows.
type liveProgram struct {
	t       *testing.T
	command *exec.Cmd
	output  *bytes.Buffer // standard output and error, interleaved
	stdout  *bytes.Buffer
	stderr  *bytes.Buffer
	done    chan error
}

func startLive(t *testing.T, executable string) *liveProgram {
	t.Helper()
	command := exec.Command(executable)
	command.Dir = t.TempDir()
	output, stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}, &bytes.Buffer{}
	shared := &lockedWriter{target: output}
	command.Stdout = io.MultiWriter(shared, stdout)
	command.Stderr = io.MultiWriter(shared, stderr)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	live := &liveProgram{t: t, command: command, output: output, stdout: stdout, stderr: stderr, done: make(chan error, 1)}
	go func() { live.done <- command.Wait() }()
	t.Cleanup(func() {
		select {
		case <-live.done:
		default:
			_ = command.Process.Kill()
			<-live.done
			// A helper process may outlive a killed program.
			_ = exec.Command("pkill", "-x", "ahdgui").Run()
			_ = exec.Command("pkill", "-x", "ahdgraphics").Run()
		}
	})
	return live
}

// lockedWriter lets the program's two streams share one buffer.
type lockedWriter struct {
	mu     sync.Mutex
	target io.Writer
}

func (w *lockedWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.target.Write(data)
}

// window waits for a top-level window titled exactly title and focuses it.
func (live *liveProgram) window(title string) string {
	live.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		found, _ := xtool("xdotool", "search", "--onlyvisible", "--name", "^"+title+"$")
		if ids := strings.Fields(string(found)); len(ids) > 0 {
			id := ids[len(ids)-1]
			_, _ = xtool("xdotool", "windowfocus", "--sync", id)
			time.Sleep(400 * time.Millisecond)
			return id
		}
		select {
		case err := <-live.done:
			live.done <- err
			live.t.Fatalf("the program ended before showing %q: %v\n%s", title, err, live.output.String())
		default:
		}
		time.Sleep(100 * time.Millisecond)
	}
	live.t.Fatalf("no window titled %q appeared\n%s", title, live.output.String())
	return ""
}

// keys presses each key the way a person does: down, held, up. The windows
// sample key state once per frame, so a press and release sent together can
// fall between two frames of a slow (for example -race) program and be lost.
func (live *liveProgram) keys(keys ...string) {
	live.t.Helper()
	for _, key := range keys {
		if _, err := xtool("xdotool", "keydown", key); err != nil {
			live.t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
		if _, err := xtool("xdotool", "keyup", key); err != nil {
			live.t.Fatal(err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// openWindows names the visible windows, for a failure report.
func openWindows() string {
	found, _ := xtool("xdotool", "search", "--onlyvisible", "--name", ".")
	var names []string
	for _, id := range strings.Fields(string(found)) {
		name, _ := xtool("xdotool", "getwindowname", id)
		names = append(names, strings.TrimSpace(string(name)))
	}
	return strings.Join(names, ", ")
}

func (live *liveProgram) typeText(text string) {
	live.t.Helper()
	// The focused window and the time xdotool took are logged: in run
	// 46684764949 the helper-mode form lost typed text once (the Tab keys
	// before and after it arrived), and this shows where if it happens again.
	focused, _ := xtool("xdotool", "getwindowfocus")
	began := time.Now()
	// xdotool types non-ASCII text only in a UTF-8 locale (see xtool).
	output, err := xtool("xdotool", "type", "--delay", "80", text)
	if err != nil {
		live.t.Fatalf("xdotool type: %v %s", err, output)
	}
	live.t.Logf("typed %q into window %s in %v %s", text, strings.TrimSpace(string(focused)), time.Since(began).Round(time.Millisecond), strings.TrimSpace(string(output)))
	time.Sleep(300 * time.Millisecond)
}

// screenshot returns the window's contents, cut from the screen at the
// window's geometry, retrying a capture that timed out.
func (live *liveProgram) screenshot(id string) *image.RGBA {
	live.t.Helper()
	geometry, err := xtool("xdotool", "getwindowgeometry", "--shell", id)
	if err != nil {
		live.t.Fatalf("%v; visible windows: [%s]\n%s", err, openWindows(), live.output.String())
	}
	values := map[string]string{}
	for _, line := range strings.Fields(string(geometry)) {
		if key, value, ok := strings.Cut(line, "="); ok {
			values[key] = value
		}
	}
	crop := values["WIDTH"] + "x" + values["HEIGHT"] + "+" + values["X"] + "+" + values["Y"]
	var data []byte
	for attempt := 0; attempt < 3; attempt++ {
		if data, err = xtool("import", "-window", "root", "-crop", crop, "+repage", "png:-"); err == nil {
			break
		}
		live.t.Logf("screenshot attempt %d: %v", attempt+1, err)
	}
	if err != nil {
		live.t.Fatalf("%v; visible windows: [%s]\n%s", err, openWindows(), live.output.String())
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		live.t.Fatal(err)
	}
	// CI keeps the screenshots as evidence for review.
	if directory := os.Getenv("AHDCODE_TEST_SCREENSHOT_DIR"); directory != "" {
		name := strings.NewReplacer("/", "-", " ", "_").Replace(live.t.Name()) + ".png"
		if err := os.MkdirAll(directory, 0o755); err == nil {
			_ = os.WriteFile(filepath.Join(directory, name), data, 0o644)
		}
	}
	bounds := decoded.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	for y := 0; y < bounds.Dy(); y++ {
		for x := 0; x < bounds.Dx(); x++ {
			rgba.Set(x, y, decoded.At(bounds.Min.X+x, bounds.Min.Y+y))
		}
	}
	return rgba
}

// finish waits for the program to end by itself.
func (live *liveProgram) finish() string {
	live.t.Helper()
	select {
	case err := <-live.done:
		live.done <- err
		if err != nil {
			live.t.Fatalf("program failed: %v\n%s", err, live.output.String())
		}
	case <-time.After(60 * time.Second):
		live.t.Fatalf("the program did not end; visible windows: [%s]\n%s", openWindows(), live.output.String())
	}
	return live.output.String()
}

func sameImage(a, b *image.RGBA) bool {
	return a.Bounds() == b.Bounds() && bytes.Equal(a.Pix, b.Pix)
}

// realWindowModes builds source in helper mode (with freshly built helpers)
// and in-process, for a test body that drives either the same way.
func realWindowModes(t *testing.T, source string, body func(t *testing.T, mode string, executable string)) {
	requireRealWindows(t)
	realWindowMu.Lock()
	defer realWindowMu.Unlock()
	for _, mode := range windowModes {
		t.Run(mode.name, func(t *testing.T) {
			useHeadlessGUI(t, "")
			useHeadlessGraphics(t)
			for _, name := range []string{"AHDCODE_GUI_HEADLESS", "AHDCODE_GUI_HEADLESS_EVENTS", "AHDCODE_GRAPHICS_HEADLESS"} {
				t.Setenv(name, "")
			}
			body(t, mode.name, buildWindowProgramIn(t, mode.inProcess, source))
		})
	}
}

const realFormProgram = `bring GUI
from GUI bring (Window, Container, TextInput, Button, Label)
window: Window := GUI.window(title: "RealForm", width: 320, height: 160)
form: Container := window.column()
name: TextInput := form.textInput(placeholder: "name")
save: Button := form.button("Save")
status: Label := form.label("Ready")
saveClicked: Function := () -> Nothing uses [@name, @status, @window] {
    status.setText("Saved {name.text()}")
    write(status.text())
    window.close()
}
save.onClick(saveClicked)
window.wait()
write("after wait {window.isOpen()} {name.text()}")
`

// Typing, focus movement, a Button callback and close behave identically,
// and the window shows the same pixels, in both modes.
func TestRealWindowFormModesAgree(t *testing.T) {
	shots := map[string]*image.RGBA{}
	realWindowModes(t, realFormProgram, func(t *testing.T, mode, executable string) {
		live := startLive(t, executable)
		id := live.window("RealForm")
		live.keys("Tab")
		live.typeText("Ayşe 1")
		live.keys("Tab")
		shots[mode] = live.screenshot(id)
		live.keys("space")
		if out := live.finish(); out != "Saved Ayşe 1\nafter wait false Ayşe 1\n" {
			t.Fatalf("output %q", out)
		}
	})
	if shots["helper"] == nil || shots["inprocess"] == nil || !sameImage(shots["helper"], shots["inprocess"]) {
		t.Fatal("the two modes drew the form differently")
	}
}

const realStackProgram = `bring GUI
from GUI bring (Window, Container, Button)
first: Window := GUI.window(title: "First", width: 300, height: 120)
firstForm: Container := first.column()
done: Button := firstForm.button("Done")
done.onClick(lambda [@first] () -> first.close())
second: Window := GUI.window(title: "Second", width: 260, height: 100)
secondForm: Container := second.column()
closer: Button := secondForm.button("Close")
closer.onClick(lambda [@second] () -> second.close())
second.wait()
write("second closed, first open={first.isOpen()}")
first.wait()
write("first closed")
`

// Two Windows: the helper shows two OS windows; in-process shows one OS
// window whose newest surface is on top, and closing it reveals the first.
// The program sees the same Windows and the same order either way.
func TestRealWindowSeveralWindows(t *testing.T) {
	realWindowModes(t, realStackProgram, func(t *testing.T, mode, executable string) {
		live := startLive(t, executable)
		second := live.window("Second")
		if mode == "inprocess" {
			found, _ := xtool("xdotool", "search", "--onlyvisible", "--name", "^First$")
			if strings.TrimSpace(string(found)) != "" {
				t.Fatal("in-process, the covered Window must not be a separate visible window")
			}
		}
		live.keys("Tab", "space")
		first := live.window("First")
		if mode == "inprocess" && first != second {
			t.Fatalf("in-process, the first Window should be revealed in the same OS window (%s), got %s", second, first)
		}
		live.keys("Tab", "space")
		if out := live.finish(); out != "second closed, first open=true\nfirst closed\n" {
			t.Fatalf("output %q", out)
		}
	})
}

const realDialogProgram = `bring GUI
from GUI bring (Window, Container, Button)
window: Window := GUI.window(title: "Main", width: 300, height: 120)
form: Container := window.column()
ask: Button := form.button("Ask")
asked: Function := () -> Nothing uses [@window] {
    answer: Local Bool := GUI.confirm("Question", "Continue?")
    write("answer {answer}")
    window.close()
}
ask.onClick(asked)
window.wait()
write("done")
`

// A confirmation dialog opens over its Window, takes keyboard input, and
// answers the program; on Linux both modes draw the same AhdCode dialog.
func TestRealWindowDialogModesAgree(t *testing.T) {
	shots := map[string]*image.RGBA{}
	realWindowModes(t, realDialogProgram, func(t *testing.T, mode, executable string) {
		live := startLive(t, executable)
		live.window("Main")
		live.keys("Tab", "space")
		dialog := live.window("Question")
		shots[mode] = live.screenshot(dialog)
		live.keys("Tab", "Tab", "space")
		if out := live.finish(); out != "answer true\ndone\n" {
			t.Fatalf("output %q", out)
		}
	})
	if shots["helper"] == nil || shots["inprocess"] == nil || !sameImage(shots["helper"], shots["inprocess"]) {
		t.Fatal("the two modes drew the dialog differently")
	}
}

const realCanvasProgram = `bring Graphics
from Graphics bring Canvas
canvas: Canvas := Graphics.open(width: 200, height: 150, title: "RealCanvas", background: "white")
canvas.rectangle(-60, -40, 120, 80, "blue", "yellow", 3)
canvas.circle(0, 0, 25, "red", "red", 2)
canvas.text(-80, 55, "AhdCode", "black", 16)
ticks: Int := 0
tick: Function := () -> Nothing uses [@ticks] {
    ticks = ticks + 1
}
canvas.every(30, tick)
pressed: Function := (key: String) -> Nothing uses [@canvas, @ticks] {
    write("key {key} ticked={ticks > 0}")
    canvas.close()
}
canvas.onKey(pressed)
canvas.wait()
write("closed")
`

// A Canvas draws the same pixels, runs its timer, and receives keys in both
// modes.
func TestRealWindowCanvasModesAgree(t *testing.T) {
	shots := map[string]*image.RGBA{}
	realWindowModes(t, realCanvasProgram, func(t *testing.T, mode, executable string) {
		live := startLive(t, executable)
		id := live.window("RealCanvas")
		time.Sleep(500 * time.Millisecond)
		shots[mode] = live.screenshot(id)
		live.keys("q")
		if out := live.finish(); out != "key Q ticked=true\nclosed\n" {
			t.Fatalf("output %q", out)
		}
	})
	if shots["helper"] == nil || shots["inprocess"] == nil || !sameImage(shots["helper"], shots["inprocess"]) {
		t.Fatal("the two modes drew the Canvas differently")
	}
}

// realWindowRaceSource drives itself, so the race detector sees every
// concurrent path without depending on input timing: a Canvas draws on its
// timer beneath a GUI Window whose timer commits SQLite transactions, while
// a background task counts rows through checkpoints; after ten commits the
// Window closes itself. (Real input is covered by the parity tests above.)
const realWindowRaceSource = `bring GUI
bring Graphics
bring SQLite
from GUI bring (Window, Container, Label, Task)
from Graphics bring Canvas
from SQLite bring Database
db: Database := SQLite.open("notes.db")
db.execute("CREATE TABLE IF NOT EXISTS notes (body TEXT NOT NULL)")
canvas: Canvas := Graphics.open(width: 120, height: 90, title: "RaceCanvas", background: "white")
canvas.every(10, lambda [@canvas] () -> canvas.circle(0, 0, 5))
window: Window := GUI.window(title: "RaceNotes", width: 300, height: 140)
form: Container := window.column()
status: Label := form.label("starting")
commits: Int := 0
commit: Function := () -> Nothing uses [@db, @commits, @status, @window] {
    db.begin()
    db.execute("INSERT INTO notes VALUES (?)", [SQLite.fromString("note {commits}")])
    db.commit()
    commits = commits + 1
    status.setText("commits {commits}")
    if commits == 10 {
        window.close()
    }
}
window.every(30, commit)
counter: Task := window.task(lambda [@db] () -> db.query("SELECT COUNT(*) AS n FROM notes")[0]["n"].int())
window.wait()
canvas.close()
write("saved {db.query("SELECT COUNT(*) AS n FROM notes")[0]["n"].int()}")
db.close()
`

// In-process, a GUI Window, a Canvas with a timer and in-process SQLite run
// together under the race detector with real windows and real input.
func TestRealWindowsUnderTheRaceDetector(t *testing.T) {
	requireRealWindows(t)
	realWindowMu.Lock()
	defer realWindowMu.Unlock()
	executable := buildRaceProgram(t, realWindowRaceSource)
	t.Setenv("AHDCODE_GUI_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdgui"))
	t.Setenv("AHDCODE_GRAPHICS_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdgraphics"))
	live := startLive(t, executable)
	live.window("RaceNotes")
	out := live.finish()
	if strings.Contains(out, "DATA RACE") || !strings.HasSuffix(out, "saved 10\n") {
		t.Fatalf("output:\n%s", out)
	}
}

// requireDisplay is requireRealWindows for tests that drive themselves and
// need no input or capture tools, so they also run on macOS and Windows.
func requireDisplay(t *testing.T) {
	t.Helper()
	if os.Getenv("AHDCODE_TEST_REAL_WINDOWS") != "1" {
		t.Skip("set AHDCODE_TEST_REAL_WINDOWS=1 with a display to open real windows")
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Fatal("AHDCODE_TEST_REAL_WINDOWS=1 needs DISPLAY or WAYLAND_DISPLAY")
	}
}

// knownPlatformMessage is a message the operating system itself prints for
// an Ebitengine window, in helper mode as much as in-process. On the hosted
// macOS runners Core Animation logs failed Metal drawable allocations while a
// window starts; CI run 46470318459 showed the GUI helper alone printing 45
// such lines for one window (the runtime discards a helper's standard error,
// so they were never seen). In-process they reach the program's standard
// error, which is the one documented difference.
func knownPlatformMessage(line string) bool {
	return runtime.GOOS == "darwin" && strings.Contains(line, "[CAMetalLayer nextDrawable] returning nil because allocation failed")
}

// realSelfDrivenProgram opens real windows one after another and closes
// each from its own timer: a GUI Window, then a Canvas, then a GUI Window
// again. In-process this exercises the main-thread hand-over, the window
// loop hiding while nothing is open and showing again, and timers in both
// modules; it needs no input, so it runs on every desktop OS.
const realSelfDrivenProgram = `bring GUI
bring Graphics
from GUI bring (Window, Container, Label)
from Graphics bring Canvas
window: Window := GUI.window(title: "SelfGUI", width: 300, height: 120)
form: Container := window.column()
status: Label := form.label("start")
guiTicks: Int := 0
guiStep: Function := () -> Nothing uses [@guiTicks, @status, @window] {
    guiTicks = guiTicks + 1
    status.setText("tick {guiTicks}")
    if guiTicks == 5 {
        window.close()
    }
}
window.every(40, guiStep)
window.wait()
write("window {status.text()} open={window.isOpen()}")
canvas: Canvas := Graphics.open(width: 160, height: 120, title: "SelfCanvas", background: "white")
canvasTicks: Int := 0
canvasStep: Function := () -> Nothing uses [@canvasTicks, @canvas] {
    canvasTicks = canvasTicks + 1
    canvas.circle(0, 0, canvasTicks * 5)
    if canvasTicks == 5 {
        canvas.close()
    }
}
canvas.every(40, canvasStep)
canvas.wait()
write("canvas {canvasTicks} open={canvas.isOpen()}")
again: Window := GUI.window(title: "SelfAgain", width: 200, height: 80)
againForm: Container := again.column()
againForm.label("again")
againTicks: Int := 0
againStep: Function := () -> Nothing uses [@againTicks, @again] {
    againTicks = againTicks + 1
    if againTicks == 3 {
        again.close()
    }
}
again.every(40, againStep)
again.wait()
write("again {againTicks} open={again.isOpen()}")
`

func TestRealWindowSelfDrivenModesAgree(t *testing.T) {
	requireDisplay(t)
	realWindowMu.Lock()
	defer realWindowMu.Unlock()
	want := "window tick 5 open=false\ncanvas 5 open=false\nagain 3 open=false\n"
	for _, mode := range windowModes {
		t.Run(mode.name, func(t *testing.T) {
			useHeadlessGUI(t, "")
			useHeadlessGraphics(t)
			for _, name := range []string{"AHDCODE_GUI_HEADLESS", "AHDCODE_GUI_HEADLESS_EVENTS", "AHDCODE_GRAPHICS_HEADLESS"} {
				t.Setenv(name, "")
			}
			t.Setenv("AHDCODE_HOST_TRACE", "1")
			executable := buildWindowProgramIn(t, mode.inProcess, realSelfDrivenProgram)
			live := startLive(t, executable)
			live.finish()
			if live.stdout.String() != want {
				t.Fatalf("output %q, want %q\nall output:\n%s", live.stdout.String(), want, live.output.String())
			}
			// Anything on standard error other than the host's own trace is
			// a message the platform or a library printed: report it.
			var unexpected []string
			for _, line := range strings.Split(strings.TrimSpace(live.stderr.String()), "\n") {
				if line != "" && !strings.HasPrefix(line, "host ") && !knownPlatformMessage(line) {
					unexpected = append(unexpected, line)
				}
			}
			if len(unexpected) > 0 {
				t.Fatalf("%d unexpected lines on standard error; the program's output, in order:\n%s", len(unexpected), live.output.String())
			}
		})
	}
}
