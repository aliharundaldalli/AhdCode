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
	"sort"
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

// startLog reads the device log from now on: the program's lines (GoLog),
// crashes, and the activity manager's view of the application. The device's
// log is never cleared (on a person's phone it holds every application's
// log): reading starts at the device's current second, and lines before a
// unique start marker this test writes are skipped.
func (d *device) startLog() {
	d.t.Helper()
	d.stopLog()
	since := strings.TrimSpace(d.shell("date '+%m-%d %H:%M:%S.000'"))
	marker := fmt.Sprintf("ahdcode-test-start %d", time.Now().UnixNano())
	// IInputConnectionWrapper and RemoteInputConnectionImpl report input
	// method calls made on a connection that is no longer active.
	command := exec.Command(d.adb, "logcat", "-T", since, "-v", "brief", "GoLog:I", "AhdCode:D", "AndroidRuntime:E", "DEBUG:*",
		"IInputConnectionWrapper:*", "RemoteInputConnectionImpl:*", "InputMethodManager:*", "LatinIME:*",
		"ActivityManager:I", "ActivityTaskManager:I", "*:S")
	output, err := command.StdoutPipe()
	if err != nil {
		d.t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		d.t.Fatalf("adb logcat: %v", err)
	}
	defer d.shell("log", "-t", "AhdCode", marker)
	d.mu.Lock()
	d.stream, d.program, d.all = command, nil, nil
	d.mu.Unlock()
	go func() {
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		started := false
		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r")
			if !started {
				started = strings.Contains(line, marker)
				continue
			}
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
	if len(args) > 0 && (args[0] == "input" || strings.HasPrefix(args[0], "input ")) {
		d.requireFocus()
	}
	return d.run(append([]string{"shell"}, args...)...)
}

// requireFocus makes sure taps, keys and text go to the test application:
// on a person's phone, input sent while another application, a
// notification or the lock screen has the focus would act on it. If the
// test application does not have the focus within three seconds, the test
// stops without sending the input.
func (d *device) requireFocus() {
	d.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		focus := strings.TrimSpace(d.run("shell", "dumpsys window | grep -E 'mCurrentFocus='"))
		if strings.Contains(focus, d.app+"/") {
			return
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("not sending input: the test application does not have the focus (%s)", privateFocus(focus, d.app))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// privateDevice is set by tooling/android/run_device_tests.sh: the device
// is a person's phone, so failure reports keep only what concerns the test
// application and the system's own windows.
var privateDevice = os.Getenv("AHDCODE_TEST_PRIVATE_DEVICE") == "1"

// systemWindows are the windows a report may name on a person's phone.
var systemWindows = []string{"StatusBar", "NavigationBar", "Taskbar", "InputMethod", "ScreenDecor",
	"NotificationShade", "Wallpaper", "Keyguard", "ActivityRecordInputSink"}

// keepPrivate filters report lines on a person's phone: lines about the test
// application, AhdCode's own log tags, or a system window.
func keepPrivate(lines []string, app, pid string) []string {
	if !privateDevice {
		return lines
	}
	var kept []string
	for _, line := range lines {
		keep := strings.Contains(line, app) || strings.Contains(line, "AhdCode") || strings.Contains(line, "GoLog") ||
			(pid != "" && (strings.Contains(line, " "+pid+" ") || strings.Contains(line, "( "+pid+")") || strings.Contains(line, "("+pid+")")))
		for _, name := range systemWindows {
			keep = keep || strings.Contains(line, name)
		}
		if keep {
			kept = append(kept, line)
		}
	}
	return kept
}

// privateFocus names the focused window only if it is the test
// application's or the system's.
func privateFocus(focus, app string) string {
	if kept := keepPrivate([]string{focus}, app, ""); len(kept) == 0 {
		return "another application"
	}
	return focus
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
	// On a person's phone every report below keeps only lines about the
	// test application, AhdCode's tags and the system's windows.
	pidOutput, _ := exec.Command(d.adb, "shell", "pidof", d.app).Output()
	pid := strings.TrimSpace(string(pidOutput))
	lines = keepPrivate(lines, d.app, pid)
	private := func(text string) string {
		return strings.Join(keepPrivate(strings.Split(text, "\n"), d.app, pid), "\n")
	}
	// The whole device log (every tag: input dispatch, ANRs, the input
	// method) and the windows on screen, to tell a lost tap from a stalled
	// application.
	if whole, err := exec.Command(d.adb, "logcat", "-d", "-t", "400").CombinedOutput(); err == nil {
		d.t.Logf("whole device log, last 400 lines:\n%s", private(string(whole)))
	}
	if windows, err := exec.Command(d.adb, "shell", "dumpsys", "window", "windows").CombinedOutput(); err == nil {
		var summary []string
		for _, line := range strings.Split(string(windows), "\n") {
			if strings.Contains(line, "Window #") || strings.Contains(line, "mFrame=") || strings.Contains(line, "isVisible") {
				summary = append(summary, strings.TrimSpace(line))
			}
		}
		d.t.Logf("windows:\n%s", private(strings.Join(summary, "\n")))
	}
	// What is drawn over the application (dim and scrim layers) and which
	// window the input dispatcher would give a touch to.
	if layers, err := exec.Command(d.adb, "shell", "dumpsys", "SurfaceFlinger").CombinedOutput(); err == nil {
		var lines []string
		for _, line := range strings.Split(string(layers), "\n") {
			lower := strings.ToLower(line)
			if strings.Contains(lower, "dim") || strings.Contains(lower, "scrim") || strings.Contains(lower, "taskbar") {
				lines = append(lines, strings.TrimSpace(line))
			}
		}
		d.t.Logf("surface layers (dim, scrim, taskbar):\n%s", private(strings.Join(lines[:min(len(lines), 80)], "\n")))
	}
	if windows, err := exec.Command(d.adb, "shell", "dumpsys", "window", "windows").CombinedOutput(); err == nil {
		var lines []string
		keep := 0
		for _, line := range strings.Split(string(windows), "\n") {
			if strings.Contains(line, "Window #") {
				keep = 0
				if strings.Contains(line, "Taskbar") || strings.Contains(line, d.app) || strings.Contains(line, "InputMethod") {
					keep = 45
				}
			}
			if keep > 0 {
				lines = append(lines, strings.TrimSpace(line))
				keep--
			}
		}
		d.t.Logf("taskbar, input method and application windows:\n%s", private(strings.Join(lines, "\n")))
	}
	if input, err := exec.Command(d.adb, "shell", "dumpsys", "input").CombinedOutput(); err == nil {
		text := string(input)
		if start := strings.Index(text, "Windows:"); start >= 0 {
			section := text[start:]
			var lines []string
			for _, line := range strings.Split(section, "\n")[:min(400, strings.Count(section, "\n"))] {
				if strings.Contains(line, "name=") || strings.Contains(line, "touchableRegion") || strings.Contains(line, "frame=") {
					lines = append(lines, strings.TrimSpace(line))
				}
			}
			d.t.Logf("input dispatcher windows (top first):\n%s", private(strings.Join(lines[:min(len(lines), 60)], "\n")))
		}
	}
	focus, _ := exec.Command(d.adb, "shell", "dumpsys", "window", "displays").CombinedOutput()
	var focused []string
	for _, line := range strings.Split(string(focus), "\n") {
		if strings.Contains(line, "mCurrentFocus") || strings.Contains(line, "mFocusedApp") {
			focused = append(focused, strings.TrimSpace(line))
		}
	}
	focused = keepPrivate(focused, d.app, pid)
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

// stableArea finds the control drawn in a color once it is drawn at the
// same place in two screenshots in a row: while the keyboard opens or
// closes, the screen is laid out again and a frame can show the old image
// scaled to the new size.
func (d *device) stableArea(name string, r, g, b uint8) image.Rectangle {
	d.t.Helper()
	var previous image.Rectangle
	var seen []string
	var last image.Image
	for attempt := 0; attempt < 30; attempt++ {
		last = d.screenshot("before-" + name)
		area, found := find(last, r, g, b)
		if found && area == previous {
			return area
		}
		if found {
			previous = area
			seen = append(seen, area.String())
		} else {
			seen = append(seen, "none")
		}
		time.Sleep(400 * time.Millisecond)
	}
	// What the screen showed: the areas found in each attempt and a coarse
	// map of the last screenshot, so the job log shows the screen.
	d.t.Logf("%s areas seen: %s\nlast screen:\n%s\ncommonest colors: %s", name, strings.Join(seen, " "), screenMap(last), commonColors(last, 8))
	d.fail("no %s control (#%02X%02X%02X) is steadily on the screen", name, r, g, b)
	return image.Rectangle{}
}

// commonColors lists a screenshot's most frequent exact colors with their
// pixel counts.
func commonColors(picture image.Image, count int) string {
	if picture == nil {
		return "(none)"
	}
	counts := map[[3]uint8]int{}
	bounds := picture.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := picture.At(x, y).RGBA()
			counts[[3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}]++
		}
	}
	type entry struct {
		color [3]uint8
		count int
	}
	var entries []entry
	for color, n := range counts {
		entries = append(entries, entry{color, n})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].count > entries[j].count })
	var parts []string
	for _, e := range entries[:min(count, len(entries))] {
		parts = append(parts, fmt.Sprintf("#%02X%02X%02X×%d", e.color[0], e.color[1], e.color[2], e.count))
	}
	return strings.Join(parts, " ")
}

// screenMap draws a screenshot as 27 columns of characters, one per
// block: C cyan, M magenta, Y yellow, G green, W white, K black, . other.
func screenMap(picture image.Image) string {
	if picture == nil {
		return "(none)"
	}
	bounds := picture.Bounds()
	const columns = 27
	cell := max(bounds.Dx()/columns, 1)
	var builder strings.Builder
	for y := bounds.Min.Y + cell/2; y < bounds.Max.Y; y += cell {
		for x := bounds.Min.X + cell/2; x < bounds.Max.X; x += cell {
			pr, pg, pb, _ := picture.At(x, y).RGBA()
			r, g, b := pr>>8, pg>>8, pb>>8
			high := func(v uint32) bool { return v > 200 }
			low := func(v uint32) bool { return v < 60 }
			switch {
			case low(r) && high(g) && high(b):
				builder.WriteByte('C')
			case high(r) && low(g) && high(b):
				builder.WriteByte('M')
			case high(r) && high(g) && low(b):
				builder.WriteByte('Y')
			case low(r) && high(g) && low(b):
				builder.WriteByte('G')
			case high(r) && high(g) && high(b):
				builder.WriteByte('W')
			case low(r) && low(g) && low(b):
				builder.WriteByte('K')
			default:
				builder.WriteByte('.')
			}
		}
		builder.WriteByte('\n')
	}
	return builder.String()
}

// tapColor taps the middle of the control drawn in that color.
func (d *device) tapColor(name string, r, g, b uint8) image.Rectangle {
	d.t.Helper()
	area := d.stableArea(name, r, g, b)
	point := center(area)
	d.t.Logf("%s tap %s at %v (area %v)", time.Now().UTC().Format("15:04:05.000"), name, point, area)
	d.shell("input", "tap", strconv.Itoa(point.X), strconv.Itoa(point.Y))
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

// center is the middle of a control found on the screen.
func center(area image.Rectangle) image.Point {
	return image.Pt((area.Min.X+area.Max.X)/2, (area.Min.Y+area.Max.Y)/2)
}

// tapEnd taps the right end of a text field, so the caret goes after its text.
func (d *device) tapEnd(name string, color [3]uint8) {
	d.t.Helper()
	area := d.stableArea(name, color[0], color[1], color[2])
	d.shell("input", "tap", strconv.Itoa(area.Max.X-12), strconv.Itoa(center(area).Y))
}

// typeSlowly types ASCII text one key at a time, about 150 ms apart, a
// person's typing speed. The keyboard test also types a whole string in one
// command, which arrives within a few milliseconds (defect D7).
func (d *device) typeSlowly(text string) {
	d.t.Helper()
	for _, character := range text {
		d.shell("input", "text", string(character))
		time.Sleep(150 * time.Millisecond)
	}
}

// tapQuickly taps the points in one shell command, as fast as the device's
// input tool can: each tap goes down and up within milliseconds.
func (d *device) tapQuickly(points ...image.Point) {
	d.t.Helper()
	var commands []string
	for _, point := range points {
		commands = append(commands, fmt.Sprintf("input tap %d %d", point.X, point.Y))
	}
	d.shell(strings.Join(commands, "; "))
}

// traced waits for a log line from the application (the window loop's
// trace, tag GoLog, or the activity's, tag AhdCode) containing want, and
// consumes it: the next call for the same text waits for the next line.
func (d *device) traced(want string) string {
	d.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		d.mu.Lock()
		for index, line := range d.all {
			if !strings.HasPrefix(line, "(seen) ") && (strings.Contains(line, "GoLog") || strings.Contains(line, "AhdCode")) && strings.Contains(line, want) {
				d.all[index] = "(seen) " + line
				d.mu.Unlock()
				return line
			}
		}
		d.mu.Unlock()
		if time.Now().After(deadline) {
			d.fail("the window loop never traced %q", want)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// forget marks every line read so far as seen, so that traced waits for
// what happens next.
func (d *device) forget() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for index, line := range d.all {
		if !strings.HasPrefix(line, "(seen) ") {
			d.all[index] = "(seen) " + line
		}
	}
}

// layouts are the view sizes the window loop was laid out at, in order.
func (d *device) layouts() []image.Point {
	d.mu.Lock()
	defer d.mu.Unlock()
	var sizes []image.Point
	pattern := regexp.MustCompile(`host \S+ layout (\d+)x(\d+)`)
	for _, line := range d.all {
		if match := pattern.FindStringSubmatch(line); match != nil {
			width, _ := strconv.Atoi(match[1])
			height, _ := strconv.Atoi(match[2])
			sizes = append(sizes, image.Pt(width, height))
		}
	}
	return sizes
}

// useSetting sets a secure setting for the test and restores its earlier
// value, or its absence, when the test ends.
func (d *device) useSetting(name, value string) { d.t.Helper(); d.useSettingIn("secure", name, value) }

// useSettingIn changes a device setting for the test and puts back what it
// was, so that running the tests on a person's phone leaves its settings
// (rotation, keyboards) as they were.
func (d *device) useSettingIn(namespace, name, value string) {
	d.t.Helper()
	earlier := strings.TrimSpace(d.shell("settings", "get", namespace, name))
	d.shell("settings", "put", namespace, name, value)
	d.t.Cleanup(func() {
		if earlier == "null" || earlier == "" {
			exec.Command(d.adb, "shell", "settings", "delete", namespace, name).Run()
		} else {
			exec.Command(d.adb, "shell", "settings", "put", namespace, name, earlier).Run()
		}
	})
}

// imeState summarizes the input method manager's view, for a failure report.
func (d *device) imeState() string {
	methods, _ := exec.Command(d.adb, "shell", "dumpsys", "input_method").CombinedOutput()
	var facts []string
	for _, line := range strings.Split(string(methods), "\n") {
		if regexp.MustCompile(`(?i)inputshown|showrequested|inputviewshown|hardkeyboard|mCurFocusedWindow`).MatchString(line) {
			facts = append(facts, strings.TrimSpace(line))
		}
	}
	setting, _ := exec.Command(d.adb, "shell", "settings", "get", "secure", "show_ime_with_hard_keyboard").CombinedOutput()
	return "show_ime_with_hard_keyboard=" + strings.TrimSpace(string(setting)) + "\n" + strings.Join(facts, "\n")
}

// keyboardShown reports whether the on-screen keyboard is showing, as the
// input method manager records it.
func (d *device) keyboardShown() bool {
	d.t.Helper()
	return strings.Contains(d.shell("dumpsys", "input_method"), "mInputShown=true")
}

func (d *device) waitKeyboard(shown bool) {
	d.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for d.keyboardShown() != shown {
		if time.Now().After(deadline) {
			d.fail("the on-screen keyboard is %v, want %v\ninput method state:\n%s", !shown, shown, d.imeState())
		}
		time.Sleep(500 * time.Millisecond)
	}
	d.screenshot(fmt.Sprintf("keyboard-%v", shown))
}

// imeTest acts as the input method on the focused view (op compose, commit,
// delete or finish), through the APK's test receiver.
func (d *device) imeTest(op, text string) {
	d.t.Helper()
	quoted := "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
	d.shell("am broadcast -a " + d.app + ".IME_TEST --es op " + op + " --es text " + quoted)
	d.traced("ime test " + op + " true")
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
	// This test types with hardware key events; the emulator reports a
	// hardware keyboard, so the on-screen one stays hidden, as on a phone
	// with a keyboard attached. (The keyboard test turns it on, and back.)
	d.useSetting("show_ime_with_hard_keyboard", "0")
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
	d.typeSlowly("Ayse")
	d.tap("save", magenta)
	d.expect("save 1 name=Ayse")
	save := d.tap("save", magenta)
	d.expect("save 2 name=Ayse")

	// Three taps in a row, each down and up within milliseconds: three clicks.
	d.tapQuickly(center(save), center(save), center(save))
	d.expectCount("save 5 name=Ayse", 1)
	// A long press is one click, when the finger lifts.
	began := time.Now()
	d.shell("input", "swipe", strconv.Itoa(center(save).X), strconv.Itoa(center(save).Y),
		strconv.Itoa(center(save).X), strconv.Itoa(center(save).Y), "1200")
	d.expect("save 6 name=Ayse")
	if held := time.Since(began); held < 1100*time.Millisecond {
		t.Fatalf("the long press clicked after %v, before the finger lifted", held)
	}
	time.Sleep(time.Second)
	if lines := strings.Join(d.logged(), "\n"); strings.Contains(lines, "save 7") {
		t.Fatalf("a long press clicked twice:\n%s", lines)
	}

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
	d.expect("closed saves=6 pauses=2 resumes=2")
	d.expectExit()
}

// F3: a tap on Save right after keys typed milliseconds apart must click
// Save, every time, and the saved text must be exactly what was typed.
// The run that showed F3 lost one such tap in 3 repetitions; this test
// repeats the sequence with the same timing, alone and combined with fast
// deletion, closing the keyboard, rotation and the background. Each step
// is traced (the activity, the main thread, the window loop, the GUI), so a
// lost tap shows where it stopped.
func TestAndroidDeviceBurstThenSave(t *testing.T) {
	apk := buildTestAPK(t, "keyboard_app.ahd", "Keyboard Test", "dev.ahdcode.test.keyboard", deviceTargets())
	d := newDevice(t, "dev.ahdcode.test.keyboard")
	d.install(apk)
	d.useSetting("show_ime_with_hard_keyboard", "1")
	d.useSettingIn("system", "accelerometer_rotation", "0")
	d.useSettingIn("system", "user_rotation", "0")
	d.startLog()
	d.launch()
	d.expect("started")

	const alphabet = "abcdefghijklmnopqrstuvwxyz"
	saves, pauses := 0, 0
	save := func(want string) {
		t.Helper()
		saves++
		d.tap("save", magenta)
		d.expect(fmt.Sprintf("save %d name=%s", saves, want))
	}
	burst := func() {
		t.Helper()
		d.tapEnd("input", cyan)
		d.waitKeyboard(true)
		time.Sleep(time.Second)
		d.forget()
		t.Logf("%s burst", time.Now().UTC().Format("15:04:05.000"))
		d.shell("input", "text", alphabet)
		time.Sleep(2 * time.Second)
	}
	clear := func() {
		t.Helper()
		d.tapEnd("input", cyan)
		d.waitKeyboard(true)
		time.Sleep(time.Second)
		d.shell("input", "keyevent", strings.TrimSpace(strings.Repeat("KEYCODE_DEL ", len(alphabet))))
		time.Sleep(2 * time.Second)
		save("")
	}
	for round := 1; round <= 8; round++ {
		burst()
		switch round % 4 {
		case 1: // Save straight after the burst, as in F3.
		case 2: // Close the keyboard first.
			d.key("KEYCODE_BACK")
			d.waitKeyboard(false)
		case 3: // Rotate, and back.
			d.shell("settings", "put", "system", "user_rotation", "1")
			time.Sleep(3 * time.Second)
			d.shell("settings", "put", "system", "user_rotation", "0")
			time.Sleep(3 * time.Second)
		case 0: // The background, and back.
			pauses++
			d.key("KEYCODE_HOME")
			d.expect(fmt.Sprintf("paused %d name=%s", pauses, alphabet))
			d.launch()
			d.expectCount("resumed", pauses)
		}
		save(alphabet)
		clear()
	}
	if d.keyboardShown() {
		d.key("KEYCODE_BACK")
		d.waitKeyboard(false)
	}
	d.key("KEYCODE_BACK")
	d.expect("closed name=")
	d.expectExit()
}

// D12: keys typed at once after the tap that focuses a TextInput, before
// the platform text field has taken the keyboard focus, must not be lost.
// The release test lost the first of "Ok" this way (run 47156989325).
func TestAndroidDeviceTypeRightAfterTap(t *testing.T) {
	apk := buildTestAPK(t, "gui_app.ahd", "GUI Test", "dev.ahdcode.test.gui", deviceTargets())
	d := newDevice(t, "dev.ahdcode.test.gui")
	d.useSetting("show_ime_with_hard_keyboard", "0")
	d.install(apk)
	d.startLog()
	d.launch()
	d.expect("started")
	input := d.stableArea("input", cyan[0], cyan[1], cyan[2])
	save := d.stableArea("save", magenta[0], magenta[1], magenta[2])
	want := ""
	for round, word := range []string{"Ok", "Hi", "Yes", "Go"} {
		// The tap and the first key in one shell command: the key arrives
		// within milliseconds of the tap.
		point := center(input)
		d.shell("input tap " + strconv.Itoa(input.Max.X-12) + " " + strconv.Itoa(point.Y) + "; input text " + word[:1])
		time.Sleep(150 * time.Millisecond)
		d.shell("input", "text", word[1:])
		time.Sleep(time.Second)
		want += word
		d.shell("input", "tap", strconv.Itoa(center(save).X), strconv.Itoa(center(save).Y))
		d.expect(fmt.Sprintf("save %d name=%s", round+1, want))
	}
	d.key("KEYCODE_BACK")
	d.expect("closed saves=4 pauses=0 resumes=0")
	d.expectExit()
}

// A release APK, as published, on the device: it starts, takes taps and
// typing, pauses and resumes, and ends; it is not debuggable, so its private
// files cannot be read through adb (run-as), and it has no trace switch.
func TestAndroidDeviceRelease(t *testing.T) {
	if os.Getenv("AHDCODE_TEST_ANDROID") != "1" {
		t.Skip("set AHDCODE_TEST_ANDROID=1 with the Android SDK and NDK installed (see `ahdcode doctor mobile`)")
	}
	d := newDevice(t, "dev.ahdcode.test.release")
	keystore, alias := releaseKey(t)
	result := packageRelease(t, "apk", keystore, alias)
	if result.Application == "" {
		t.Fatalf("release packaging failed:\n%s", diagnosticText(result))
	}
	d.useSetting("show_ime_with_hard_keyboard", "0")
	d.install(result.Application)
	d.startLog()
	d.launch() // the trace extra is ignored by a release
	d.expect("started")
	d.tap("input", cyan)
	d.typeSlowly("Ok")
	d.tap("save", magenta)
	d.expect("save 1 name=Ok")
	d.key("KEYCODE_HOME")
	d.expect("paused 1")
	d.launch()
	d.expect("resumed 1")
	// run-as must fail: only a debuggable package lets adb into its files.
	output, err := exec.Command(d.adb, "shell", "run-as", d.app, "ls").CombinedOutput()
	if err == nil || !strings.Contains(string(output), "not debuggable") {
		t.Errorf("run-as on a release: %v %q", err, output)
	}
	// Only this application's own lines count: an application left running
	// by an earlier test may still write its trace.
	pid := strings.TrimSpace(d.shell("pidof", d.app))
	if pid == "" {
		t.Fatal("the release application is not running")
	}
	d.mu.Lock()
	for _, line := range d.all {
		mine := strings.Contains(line, "( "+pid+"): host ") || strings.Contains(line, "("+pid+"): host ")
		if strings.Contains(line, "GoLog") && mine {
			t.Errorf("a release wrote the window loop's trace: %q", line)
			break
		}
	}
	d.mu.Unlock()
	d.key("KEYCODE_BACK")
	d.expect("closed saves=1 pauses=1 resumes=1")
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
	center := center(area)
	d.shell("input", "tap", strconv.Itoa(center.X), strconv.Itoa(center.Y))
	if match := d.expectMatch(`click 1 x=(-?[0-9.]+) y=(-?[0-9.]+)`); !near(match[1], 0) || !near(match[2], 0) {
		t.Fatalf("a tap in the middle reported %s", match[0])
	}
	// A quarter of the Canvas to the right and up is (50, 50) of 200.
	d.shell("input", "tap", strconv.Itoa(center.X+area.Dx()/4), strconv.Itoa(center.Y-area.Dy()/4))
	if match := d.expectMatch(`click 2 x=(-?[0-9.]+) y=(-?[0-9.]+)`); !near(match[1], 50) || !near(match[2], 50) {
		t.Fatalf("a tap up and to the right reported %s", match[0])
	}
	// Five taps in a row, as fast as the device can send them: five clicks.
	middle := image.Pt(center.X, center.Y)
	d.tapQuickly(middle, middle, middle, middle, middle)
	d.expectMatch(`click 7 x=(-?[0-9.]+) y=(-?[0-9.]+)`)
	// After the application went to the background and came back, taps
	// still arrive, at the right place.
	d.forget()
	d.key("KEYCODE_HOME")
	d.traced("lifecycle pause")
	d.launch()
	d.traced("lifecycle resume")
	// Tap once the Canvas is steadily on the screen again, as a person
	// would: during the switch back from the launcher, a tap belongs to the
	// system's transition, not to the application.
	center = func() image.Point {
		area := d.stableArea("canvas", cyan[0], cyan[1], cyan[2])
		return image.Pt((area.Min.X+area.Max.X)/2, (area.Min.Y+area.Max.Y)/2)
	}()
	d.shell("input", "tap", strconv.Itoa(center.X), strconv.Itoa(center.Y))
	if match := d.expectMatch(`click 8 x=(-?[0-9.]+) y=(-?[0-9.]+)`); !near(match[1], 0) || !near(match[2], 0) {
		t.Fatalf("a tap after coming back reported %s", match[0])
	}
	d.expect("canvas closed")
	d.expectExit()
}

// The on-screen keyboard: tapping a TextInput opens it and the screen is laid
// out again above it; typing, deleting, Turkish letters, emoji and composing
// text reach the field; Back closes the keyboard without closing the screen;
// the text survives rotation and a trip to the background.
func TestAndroidDeviceKeyboard(t *testing.T) {
	apk := buildTestAPK(t, "keyboard_app.ahd", "Keyboard Test", "dev.ahdcode.test.keyboard", deviceTargets())
	d := newDevice(t, "dev.ahdcode.test.keyboard")
	d.install(apk)
	// Show the on-screen keyboard even though the emulator reports a
	// hardware keyboard, as a phone without one does.
	d.useSetting("show_ime_with_hard_keyboard", "1")
	d.useSettingIn("system", "accelerometer_rotation", "0")
	d.useSettingIn("system", "user_rotation", "0")
	d.startLog()
	d.launch()
	d.expect("started")

	// Opening: a tap on the field shows the keyboard, and the window loop
	// is laid out at a smaller height, above it.
	before := d.layouts()
	d.tap("input", cyan)
	d.waitKeyboard(true)
	time.Sleep(time.Second)
	after := d.layouts()
	if len(before) == 0 || len(after) <= len(before) || after[len(after)-1].Y >= before[len(before)-1].Y {
		d.fail("the screen was not laid out above the keyboard: %v then %v\n%s", before, after, d.imeState())
	}
	t.Logf("layout %v with the keyboard closed, %v open", before[len(before)-1], after[len(after)-1])
	if input, ok := find(d.screenshot("keyboard-open"), cyan[0], cyan[1], cyan[2]); !ok || input.Min.Y < d.statusBarHeight() {
		d.fail("the field is hidden or under the status bar with the keyboard open: %v", input)
	}

	// Typing and deleting with key events through the keyboard's connection.
	d.typeSlowly("Ayse")
	d.key("KEYCODE_DEL")
	d.tap("save", magenta)
	d.expect("save 1 name=Ays")

	// Unicode and composition through the input method connection, with the
	// system keyboard disabled so that the test is the only input method:
	// the system keyboard re-marks the word at the caret as composing after
	// every change (to offer suggestions), concurrently with the test, which
	// made run 46672856053 compose over that word.
	keyboards := strings.Fields(d.shell("ime", "list", "-s"))
	// The keyboard the person uses, put back afterwards.
	chosen := strings.TrimSpace(d.shell("settings", "get", "secure", "default_input_method"))
	if chosen == "" || chosen == "null" {
		if len(keyboards) > 0 {
			chosen = keyboards[0]
		}
	}
	for _, keyboard := range keyboards {
		d.shell("ime", "disable", keyboard)
	}
	t.Cleanup(func() {
		for _, keyboard := range keyboards {
			exec.Command(d.adb, "shell", "ime", "enable", keyboard).Run()
		}
		if chosen != "" {
			exec.Command(d.adb, "shell", "ime", "set", chosen).Run()
		}
	})
	d.forget()
	d.tapEnd("input", cyan)
	d.traced("ime session for field")
	d.imeTest("commit", "şe Çığ ğüİı")
	d.imeTest("compose", "xy")
	d.traced("ime composition 2 bytes")
	d.imeTest("commit", " 😀👍🏽") // replaces the composing "xy"
	d.imeTest("delete", "2")    // deletes the last two UTF-16 units: the skin tone
	d.tap("save", magenta)
	d.expect("save 2 name=Aysşe Çığ ğüİı 😀👍")

	// Composing text in progress is kept when the focus moves.
	d.forget()
	d.tapEnd("input", cyan)
	d.traced("ime session for field")
	d.imeTest("compose", "ö")
	d.traced("ime composition 2 bytes")
	d.tap("save", magenta)
	d.expect("save 3 name=Aysşe Çığ ğüİı 😀👍ö")

	// Moving the focus from one text field to another while composing:
	// the composed text stays in the field it was composed in.
	d.forget()
	d.tapEnd("city", yellow)
	d.traced("ime session for field")
	d.imeTest("commit", "Kon")
	d.imeTest("compose", "ya")
	d.traced("ime composition 2 bytes")
	d.forget()
	d.tapEnd("input", cyan)
	d.traced("ime session for field")
	d.tap("save", magenta)
	d.expect("save 4 name=Aysşe Çığ ğüİı 😀👍ö")
	d.expect("save 4 city=Konya")

	for _, keyboard := range keyboards {
		d.shell("ime", "enable", keyboard)
	}
	if chosen != "" {
		d.shell("ime", "set", chosen)
	}

	// Back closes the keyboard and not the screen.
	d.tapEnd("input", cyan)
	d.waitKeyboard(true)
	d.key("KEYCODE_BACK")
	d.waitKeyboard(false)
	time.Sleep(time.Second)
	if strings.Contains(strings.Join(d.logged(), "\n"), "closed name=") {
		d.fail("Back with the keyboard open closed the screen")
	}

	// Rotation: the screen is laid out landscape, the text is kept, and
	// taps still reach the controls.
	d.shell("settings", "put", "system", "user_rotation", "1")
	deadline := time.Now().Add(20 * time.Second)
	for {
		sizes := d.layouts()
		if last := sizes[len(sizes)-1]; last.X > last.Y {
			t.Logf("landscape layout %v", last)
			break
		}
		if time.Now().After(deadline) {
			d.fail("no landscape layout after rotating: %v", d.layouts())
		}
		time.Sleep(500 * time.Millisecond)
	}
	d.tap("save", magenta)
	d.expect("save 5 name=Aysşe Çığ ğüİı 😀👍ö")
	d.shell("settings", "put", "system", "user_rotation", "0")

	// Background with the keyboard open: the pause handler sees the text,
	// and it is still there after coming back.
	d.tapEnd("input", cyan)
	d.waitKeyboard(true)
	d.key("KEYCODE_HOME")
	d.expect("paused 1 name=Aysşe Çığ ğüİı 😀👍ö")
	d.launch()
	d.expect("resumed")
	d.tap("save", magenta)
	d.expect("save 6 name=Aysşe Çığ ğüİı 😀👍ö")

	// Typing fast with the keyboard open: 26 letters in one command, a few
	// milliseconds apart. Every character must arrive, in order (defect D7:
	// before the platform text field, runs 46687976364 and 46704420562 lost
	// or reordered letters here).
	d.tapEnd("input", cyan)
	d.waitKeyboard(true)
	time.Sleep(time.Second)
	d.forget()
	d.shell("input", "text", "abcdefghijklmnopqrstuvwxyz")
	time.Sleep(2 * time.Second)
	d.tap("save", magenta)
	d.mu.Lock()
	var inactive []string
	for _, line := range d.all {
		if !strings.HasPrefix(line, "(seen) ") && strings.Contains(strings.ToLower(line), "inactive inputconnection") {
			inactive = append(inactive, line)
		}
	}
	d.mu.Unlock()
	t.Logf("calls on an inactive input connection while typing: %d\n%s", len(inactive), strings.Join(inactive, "\n"))
	d.expect("save 7 name=Aysşe Çığ ğüİı 😀👍öabcdefghijklmnopqrstuvwxyz")

	// Deleting fast: 28 Delete keys in one command remove the 26 letters,
	// "ö" and the "👍" surrogate pair, and nothing else.
	d.tapEnd("input", cyan)
	d.waitKeyboard(true)
	time.Sleep(time.Second)
	d.shell("input", "keyevent", strings.TrimSpace(strings.Repeat("KEYCODE_DEL ", 28)))
	time.Sleep(2 * time.Second)
	d.tap("save", magenta)
	d.expect("save 8 name=Aysşe Çığ ğüİı 😀")
	d.expect("save 8 city=Konya")

	// Back with the keyboard closed closes the screen and ends the program.
	if d.keyboardShown() {
		d.key("KEYCODE_BACK")
		d.waitKeyboard(false)
	}
	d.key("KEYCODE_BACK")
	d.expect("closed name=Aysşe Çığ ğüİı 😀")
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

// On a person's phone, reports keep only the test application's lines,
// AhdCode's tags and system windows; nothing about other applications.
func TestKeepPrivateReportsOnlyTheTestApplication(t *testing.T) {
	lines := []string{
		"12-03 10:00:00.000  4321  4321 D AhdCode : activity touch 0",
		"I/GoLog   ( 4321): save 1 name=Ayse",
		"12-03 10:00:00.000   540   560 I ActivityManager: Start proc 777:com.example.chat/u0a99",
		"12-03 10:00:00.000  4321  4400 W System  : something in the test process",
		"Window #3 Window{1 u0 com.example.bank/.Main}:",
		"Window #4 Window{2 u0 dev.ahdcode.test.gui/dev.ahdcode.test.gui.MainActivity}:",
		"Window #5 Window{3 u0 StatusBar}:",
		"12-03 10:00:00.000   999   999 I Messages: a message from a friend",
	}
	privateDevice = false
	if got := keepPrivate(lines, "dev.ahdcode.test.gui", "4321"); len(got) != len(lines) {
		t.Fatalf("an emulator's report was filtered: %v", got)
	}
	privateDevice = true
	t.Cleanup(func() { privateDevice = false })
	got := strings.Join(keepPrivate(lines, "dev.ahdcode.test.gui", "4321"), "\n")
	for _, kept := range []string{"activity touch 0", "save 1 name=Ayse", "something in the test process", "dev.ahdcode.test.gui/", "StatusBar"} {
		if !strings.Contains(got, kept) {
			t.Errorf("lost %q:\n%s", kept, got)
		}
	}
	for _, dropped := range []string{"com.example.chat", "com.example.bank", "a message from a friend"} {
		if strings.Contains(got, dropped) {
			t.Errorf("kept %q:\n%s", dropped, got)
		}
	}
	if privateFocus("mCurrentFocus=Window{9 u0 com.example.bank/.Main}", "dev.ahdcode.test.gui") != "another application" {
		t.Error("another application's window was named")
	}
}
