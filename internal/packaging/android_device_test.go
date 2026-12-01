package packaging

import (
	"bufio"
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests run the Android test programs on a real device or emulator
// with adb (AHDCODE_TEST_ANDROID_DEVICE=1, AHDCODE_TEST_ANDROID=1, one device
// connected). They drive the application only from outside, as a person
// would: taps where the controls are drawn (found by their colors in a
// screenshot), key events, the Home and Back keys, and killing the process.
// What the program writes reaches the device log under the tag GoLog; the
// test reads the log as a stream from the moment it starts the application,
// so nothing depends on how long the device keeps its log.

type device struct {
	t     *testing.T
	adb   string
	app   string
	shots string
	shot  int

	mu      sync.Mutex
	stream  *exec.Cmd
	program []string // what the program wrote (GoLog), in order
	all     []string // every line read, for a failure report
}

func newDevice(t *testing.T, app string) *device {
	t.Helper()
	if os.Getenv("AHDCODE_TEST_ANDROID_DEVICE") != "1" {
		t.Skip("set AHDCODE_TEST_ANDROID_DEVICE=1 with a device or emulator connected to adb")
	}
	adb := filepath.Join(os.Getenv("ANDROID_HOME"), "platform-tools", "adb")
	d := &device{t: t, adb: adb, app: app, shots: os.Getenv("AHDCODE_TEST_SCREENSHOT_DIR")}
	if state := strings.TrimSpace(d.run("get-state")); state != "device" {
		t.Fatalf("adb get-state: %q", state)
	}
	t.Cleanup(d.stopLog)
	return d
}

// startLog clears the device log and reads it from now on: the program's
// lines (GoLog), crashes, and the activity manager's view of the application.
func (d *device) startLog() {
	d.t.Helper()
	d.stopLog()
	d.run("logcat", "-c")
	command := exec.Command(d.adb, "logcat", "-v", "brief", "GoLog:I", "AhdCode:D", "AndroidRuntime:E", "DEBUG:*",
		"ActivityManager:I", "ActivityTaskManager:I", "*:S")
	output, err := command.StdoutPipe()
	if err != nil {
		d.t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		d.t.Fatalf("adb logcat: %v", err)
	}
	d.mu.Lock()
	d.stream, d.program, d.all = command, nil, nil
	d.mu.Unlock()
	go func() {
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r")
			d.mu.Lock()
			d.all = append(d.all, line)
			// Brief format: "I/GoLog   ( 1234): text".
			if strings.HasPrefix(line, "I/GoLog") {
				if index := strings.Index(line, "): "); index >= 0 {
					d.program = append(d.program, strings.TrimSpace(line[index+3:]))
				}
			}
			d.mu.Unlock()
		}
	}()
}

func (d *device) stopLog() {
	d.mu.Lock()
	stream := d.stream
	d.stream = nil
	d.mu.Unlock()
	if stream != nil {
		stream.Process.Kill()
		stream.Wait()
	}
}

func (d *device) run(args ...string) string {
	d.t.Helper()
	command := exec.Command(d.adb, args...)
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	done := make(chan error, 1)
	if err := command.Start(); err != nil {
		d.t.Fatalf("adb %v: %v", args, err)
	}
	go func() { done <- command.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			d.t.Fatalf("adb %v: %v\n%s", args, err, output.String())
		}
	case <-time.After(90 * time.Second):
		command.Process.Kill()
		d.t.Fatalf("adb %v did not finish", args)
	}
	return output.String()
}

func (d *device) shell(args ...string) string {
	d.t.Helper()
	return d.run(append([]string{"shell"}, args...)...)
}

func (d *device) install(apk string) {
	d.t.Helper()
	exec.Command(d.adb, "uninstall", d.app).Run() // fails harmlessly when absent
	d.run("install", "-r", "-t", apk)
}

func (d *device) launch() {
	d.t.Helper()
	// ahdcode_trace makes the window loop log its transitions too.
	d.shell("am", "start", "-W", "-n", d.app+"/.MainActivity", "--ez", "ahdcode_trace", "true")
}

// logged returns what the program has written since startLog.
func (d *device) logged() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.program...)
}

// expect waits until the program has written want (one whole line).
func (d *device) expect(want string) {
	d.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		lines := d.logged()
		for _, line := range lines {
			if line == want {
				d.t.Logf("program wrote %q", want)
				return
			}
		}
		if time.Now().After(deadline) {
			d.fail("the program did not write %q; it wrote:\n%s", want, strings.Join(lines, "\n"))
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// expectCount waits until the program has written want count times.
func (d *device) expectCount(want string, count int) {
	d.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		lines := d.logged()
		seen := 0
		for _, line := range lines {
			if line == want {
				seen++
			}
		}
		if seen >= count {
			d.t.Logf("program wrote %q %d times", want, seen)
			return
		}
		if time.Now().After(deadline) {
			d.fail("the program wrote %q %d times, not %d; it wrote:\n%s", want, seen, count, strings.Join(lines, "\n"))
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// fail reports what the device shows about the application, then fails.
func (d *device) fail(format string, arguments ...any) {
	d.t.Helper()
	d.screenshot("failure")
	d.mu.Lock()
	lines := append([]string(nil), d.all...)
	d.mu.Unlock()
	if len(lines) > 200 {
		lines = lines[len(lines)-200:]
	}
	running := "not running"
	if d.running() {
		running = "running"
	}
	focus, _ := exec.Command(d.adb, "shell", "dumpsys", "window", "displays").CombinedOutput()
	var focused []string
	for _, line := range strings.Split(string(focus), "\n") {
		if strings.Contains(line, "mCurrentFocus") || strings.Contains(line, "mFocusedApp") {
			focused = append(focused, strings.TrimSpace(line))
		}
	}
	d.t.Fatalf(format+"\napplication %s; %s\ndevice log:\n%s", append(arguments, running, strings.Join(focused, "; "), strings.Join(lines, "\n"))...)
}

// expectMatch waits for a line matching pattern and returns its submatches.
func (d *device) expectMatch(pattern string) []string {
	d.t.Helper()
	compiled := regexp.MustCompile("^" + pattern + "$")
	deadline := time.Now().Add(60 * time.Second)
	for {
		lines := d.logged()
		for _, line := range lines {
			if match := compiled.FindStringSubmatch(line); match != nil {
				d.t.Logf("program wrote %q", line)
				return match
			}
		}
		if time.Now().After(deadline) {
			d.fail("the program wrote no line matching %q; it wrote:\n%s", pattern, strings.Join(lines, "\n"))
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// screenshot returns the screen and keeps it in AHDCODE_TEST_SCREENSHOT_DIR.
func (d *device) screenshot(name string) image.Image {
	d.t.Helper()
	data := d.run("exec-out", "screencap", "-p")
	picture, err := png.Decode(strings.NewReader(data))
	if err != nil {
		d.t.Fatalf("screencap: %v", err)
	}
	if d.shots != "" {
		d.shot++
		os.MkdirAll(d.shots, 0o755)
		os.WriteFile(filepath.Join(d.shots, fmt.Sprintf("%s-%02d-%s.png", d.app, d.shot, name)), []byte(data), 0o644)
	}
	return picture
}

// find returns the bounds of the pixels drawn in one color, which the test
// programs give to exactly one control each.
func find(picture image.Image, r, g, b uint8) (image.Rectangle, bool) {
	bounds := picture.Bounds()
	found := image.Rectangle{}
	count := 0
	near := func(a uint32, b uint8) bool { return int(a>>8)-int(b) < 12 && int(b)-int(a>>8) < 12 }
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			pr, pg, pb, _ := picture.At(x, y).RGBA()
			if near(pr, r) && near(pg, g) && near(pb, b) {
				point := image.Rect(x, y, x+1, y+1)
				if count == 0 {
					found = point
				} else {
					found = found.Union(point)
				}
				count++
			}
		}
	}
	return found, count > 50
}

// tapColor taps the middle of the control drawn in that color.
func (d *device) tapColor(name string, r, g, b uint8) image.Rectangle {
	d.t.Helper()
	var area image.Rectangle
	var ok bool
	for attempt := 0; attempt < 20; attempt++ {
		if area, ok = find(d.screenshot("before-"+name), r, g, b); ok {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !ok {
		d.t.Fatalf("no %s control (#%02X%02X%02X) is on the screen", name, r, g, b)
	}
	center := image.Pt((area.Min.X+area.Max.X)/2, (area.Min.Y+area.Max.Y)/2)
	d.shell("input", "tap", strconv.Itoa(center.X), strconv.Itoa(center.Y))
	return area
}

func (d *device) key(name string) { d.t.Helper(); d.shell("input", "keyevent", name) }

// running reports whether the application's process is alive.
func (d *device) running() bool {
	d.t.Helper()
	command := exec.Command(d.adb, "shell", "pidof", d.app)
	output, _ := command.Output()
	return strings.TrimSpace(string(output)) != ""
}

func (d *device) expectExit() {
	d.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for d.running() {
		if time.Now().After(deadline) {
			d.t.Fatal("the application is still running after the program ended")
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// statusBarHeight is the top system-bar inset in pixels, or 0 when the
// window dump does not say.
func (d *device) statusBarHeight() int {
	d.t.Helper()
	match := regexp.MustCompile(`type=statusBars frame=\[0,0\]\[\d+,(\d+)\]`).FindStringSubmatch(d.shell("dumpsys", "window"))
	if match == nil {
		return 0
	}
	height, _ := strconv.Atoi(match[1])
	return height
}

var (
	cyan    = [3]uint8{0x00, 0xFF, 0xFF}
	magenta = [3]uint8{0xFF, 0x00, 0xFF}
	yellow  = [3]uint8{0xFF, 0xFF, 0x00}
	green   = [3]uint8{0x00, 0xFF, 0x00}
)

func (d *device) tap(name string, color [3]uint8) image.Rectangle {
	d.t.Helper()
	return d.tapColor(name, color[0], color[1], color[2])
}

// A GUI program on a phone: it starts in the safe area, a tap is a click,
// a hardware keyboard types into the focused TextInput, Home pauses and
// coming back resumes (each once per change), a second Window is a screen
// that Back closes, and Back on the last screen ends the program and the
// application.
func TestAndroidDeviceGUI(t *testing.T) {
	apk := buildTestAPK(t, "gui_app.ahd", "GUI Test", "dev.ahdcode.test.gui", deviceTargets())
	d := newDevice(t, "dev.ahdcode.test.gui")
	d.install(apk)
	d.startLog()
	d.launch()
	d.expect("started")

	input := d.tap("input", cyan)
	if top := d.statusBarHeight(); top > 0 && input.Min.Y < top {
		t.Fatalf("the first control starts at y=%d, under the status bar (%d px)", input.Min.Y, top)
	} else {
		t.Logf("status bar %d px; first control at %v", top, input)
	}
	d.shell("input", "text", "Ayse")
	d.tap("save", magenta)
	d.expect("save 1 name=Ayse")
	d.tap("save", magenta)
	d.expect("save 2 name=Ayse")

	d.key("KEYCODE_HOME")
	d.expect("paused 1")
	d.launch()
	d.expect("resumed 1")
	d.key("KEYCODE_HOME")
	d.expect("paused 2")
	d.launch()
	d.expect("resumed 2")

	d.tap("details", yellow)
	d.expect("details open")
	d.key("KEYCODE_BACK")
	d.expect("details closed")
	d.tap("details", yellow)
	d.tap("done", green)
	d.expectCount("details closed", 2)
	d.screenshot("after-done")

	d.key("KEYCODE_BACK")
	d.expect("closed saves=2 pauses=2 resumes=2")
	d.expectExit()
}

// A Graphics Canvas is scaled to the screen keeping its proportions; a tap
// reports Canvas coordinates (origin in the middle, y up).
func TestAndroidDeviceCanvas(t *testing.T) {
	apk := buildTestAPK(t, "canvas_app.ahd", "Canvas Test", "dev.ahdcode.test.canvas", deviceTargets())
	d := newDevice(t, "dev.ahdcode.test.canvas")
	d.install(apk)
	d.startLog()
	d.launch()
	d.expect("canvas started")
	var area image.Rectangle
	var ok bool
	for attempt := 0; attempt < 20 && !ok; attempt++ {
		area, ok = find(d.screenshot("canvas"), cyan[0], cyan[1], cyan[2])
		time.Sleep(500 * time.Millisecond)
	}
	if !ok || area.Dx() < 100 {
		t.Fatalf("no Canvas on the screen: %v", area)
	}
	t.Logf("the Canvas is drawn at %v", area)
	// The Canvas keeps its proportions.
	if ratio := float64(area.Dx()) / float64(area.Dy()); ratio < 0.97 || ratio > 1.03 {
		t.Fatalf("the 200×200 Canvas is drawn %d×%d", area.Dx(), area.Dy())
	}
	// The program writes Math.round(x, 0), a Real such as "-0.0" or "50.0".
	near := func(text string, want float64) bool {
		value, err := strconv.ParseFloat(text, 64)
		return err == nil && value >= want-3 && value <= want+3
	}
	center := image.Pt((area.Min.X+area.Max.X)/2, (area.Min.Y+area.Max.Y)/2)
	d.shell("input", "tap", strconv.Itoa(center.X), strconv.Itoa(center.Y))
	if match := d.expectMatch(`click 1 x=(-?[0-9.]+) y=(-?[0-9.]+)`); !near(match[1], 0) || !near(match[2], 0) {
		t.Fatalf("a tap in the middle reported %s", match[0])
	}
	// A quarter of the Canvas to the right and up is (50, 50) of 200.
	d.shell("input", "tap", strconv.Itoa(center.X+area.Dx()/4), strconv.Itoa(center.Y-area.Dy()/4))
	if match := d.expectMatch(`click 2 x=(-?[0-9.]+) y=(-?[0-9.]+)`); !near(match[1], 50) || !near(match[2], 50) {
		t.Fatalf("a tap up and to the right reported %s", match[0])
	}
	d.expect("canvas closed")
	d.expectExit()
}

// Committed rows survive the process being killed; the database is in the
// application's private folder.
func TestAndroidDeviceSQLite(t *testing.T) {
	apk := buildTestAPK(t, "sqlite_app.ahd", "SQLite Test", "dev.ahdcode.test.sqlite", deviceTargets())
	d := newDevice(t, "dev.ahdcode.test.sqlite")
	d.install(apk)
	d.startLog()
	d.launch()
	d.expect("rows 0")
	d.tap("add", magenta)
	d.expect("added 1")
	d.tap("add", magenta)
	d.expect("added 2")
	d.shell("am", "force-stop", d.app)
	d.expectExit()
	d.startLog()
	d.launch()
	d.expect("rows 2")
	// The private folder can only be listed on a debuggable build or as root;
	// the rows surviving the kill are the evidence that matters.
	if files, err := exec.Command(d.adb, "shell", "ls", "/data/data/"+d.app+"/files").CombinedOutput(); err == nil {
		if !strings.Contains(string(files), "notes.db") {
			t.Fatalf("notes.db is not in the application's files folder: %q", files)
		}
	} else {
		t.Logf("the private folder cannot be listed here (%v); not checked", err)
	}
	d.key("KEYCODE_BACK")
	d.expect("closed rows=2")
	d.expectExit()
}

// deviceTargets builds for phones and for the emulator in one APK; the
// device chooses its own ABI.
func deviceTargets() string {
	if targets := os.Getenv("AHDCODE_TEST_ANDROID_TARGETS"); targets != "" {
		return targets
	}
	return "android-arm64,android-x64"
}
