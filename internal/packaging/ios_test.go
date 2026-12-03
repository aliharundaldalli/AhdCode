package packaging

import (
	"archive/zip"
	"bufio"
	"bytes"
	"debug/macho"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"ahdcode/internal/mobile"
)

// iOS tests need macOS with Xcode (AHDCODE_TEST_IOS=1); the Simulator run
// also needs AHDCODE_TEST_IOS_SIMULATOR=1.
func requireIOS(t *testing.T) {
	t.Helper()
	if os.Getenv("AHDCODE_TEST_IOS") != "1" || runtime.GOOS != "darwin" {
		t.Skip("set AHDCODE_TEST_IOS=1 on macOS with Xcode (see `ahdcode doctor mobile`)")
	}
}

func packageIOSTest(t *testing.T, program, name, appID, target string, configure func(*Options)) Result {
	t.Helper()
	entry, err := filepath.Abs(filepath.Join("testdata", "android", program))
	if err != nil {
		t.Fatal(err)
	}
	options := Options{Entry: entry, Name: name, Output: t.TempDir(), Target: target, AppID: appID}
	if configure != nil {
		configure(&options)
	}
	return Package(options)
}

// machoBuild is a Mach-O image's platform (2 iOS, 7 iOS Simulator) and
// minimum OS, from its LC_BUILD_VERSION command.
func machoBuild(t *testing.T, file *macho.File) (platform uint32, minimum string) {
	t.Helper()
	for _, load := range file.Loads {
		raw := load.Raw()
		if len(raw) >= 16 && file.ByteOrder.Uint32(raw[0:4]) == 0x32 {
			version := file.ByteOrder.Uint32(raw[12:16])
			return file.ByteOrder.Uint32(raw[8:12]), fmt.Sprintf("%d.%d", version>>16, (version>>8)&0xff)
		}
	}
	t.Fatal("no LC_BUILD_VERSION")
	return 0, ""
}

// checkIOSExecutable checks each architecture's platform, minimum iOS, and
// that only system libraries are linked: nothing of Xcode or the toolchain
// is in the application.
func checkIOSExecutable(t *testing.T, path string, platform uint32, arches []string) {
	t.Helper()
	var files []*macho.File
	if fat, err := macho.OpenFat(path); err == nil {
		defer fat.Close()
		for _, arch := range fat.Arches {
			files = append(files, arch.File)
		}
	} else {
		file, err := macho.Open(path)
		if err != nil {
			t.Fatalf("%s is not Mach-O: %v", path, err)
		}
		defer file.Close()
		files = append(files, file)
	}
	names := map[macho.Cpu]string{macho.CpuArm64: "arm64", macho.CpuAmd64: "x86_64"}
	var got []string
	for _, file := range files {
		got = append(got, names[file.Cpu])
		if have, minimum := machoBuild(t, file); have != platform || minimum != mobile.IOSDeploymentTarget {
			t.Errorf("%s: platform %d minimum %s, want %d %s", names[file.Cpu], have, minimum, platform, mobile.IOSDeploymentTarget)
		}
		libraries, err := file.ImportedLibraries()
		if err != nil {
			t.Fatal(err)
		}
		for _, library := range libraries {
			if !strings.HasPrefix(library, "/System/Library/") && !strings.HasPrefix(library, "/usr/lib/") {
				t.Errorf("%s links %s, which is not a system library", names[file.Cpu], library)
			}
		}
	}
	sort.Strings(got)
	sort.Strings(arches)
	if strings.Join(got, ",") != strings.Join(arches, ",") {
		t.Errorf("architectures %v, want %v", got, arches)
	}
}

func readPlist(t *testing.T, path string) map[string]any {
	t.Helper()
	output, err := exec.Command("plutil", "-convert", "json", "-o", "-", path).CombinedOutput()
	if err != nil {
		t.Fatalf("plutil: %v\n%s", err, output)
	}
	var plist map[string]any
	if err := json.Unmarshal(output, &plist); err != nil {
		t.Fatal(err)
	}
	return plist
}

func checkIOSBundle(t *testing.T, bundle, appID, label string, test bool) {
	t.Helper()
	plist := readPlist(t, filepath.Join(bundle, "Info.plist"))
	for key, want := range map[string]any{"CFBundleIdentifier": appID, "CFBundleDisplayName": label,
		"CFBundleShortVersionString": "1.0", "CFBundleVersion": "1", "MinimumOSVersion": mobile.IOSDeploymentTarget} {
		if plist[key] != want {
			t.Errorf("Info.plist %s = %v, want %v", key, plist[key], want)
		}
	}
	if _, ok := plist["CFBundleIcons"]; !ok {
		t.Error("Info.plist names no icon")
	}
	if _, ok := plist["CFBundleURLTypes"]; ok {
		t.Errorf("the application claims a URL scheme (test hooks %v)", test)
	}
	for key := range plist {
		if strings.HasSuffix(key, "UsageDescription") {
			t.Errorf("the application asks for a permission: %s", key)
		}
	}
	if _, err := os.Stat(filepath.Join(bundle, "Assets.car")); err != nil {
		t.Error("no compiled icon (Assets.car)")
	}
	filepath.Walk(bundle, func(path string, info os.FileInfo, err error) error {
		name := filepath.Base(path)
		if err == nil && (strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".m") || strings.HasSuffix(name, ".p12") ||
			strings.HasSuffix(name, ".xcframework") || strings.HasSuffix(name, ".a")) {
			t.Errorf("unexpected file %s", path)
		}
		return nil
	})
}

// A Simulator build: a .app for both Simulator architectures, signed ad
// hoc, its Info.plist, icon and links as an App Store build has them.
func TestIOSSimulatorAppContents(t *testing.T) {
	requireIOS(t)
	result := packageIOSTest(t, "gui_app.ahd", "Contents Test", "dev.ahdcode.test.contents", "ios-simulator", nil)
	if result.Application == "" {
		t.Fatalf("packaging failed:\n%s", diagnosticText(result))
	}
	checkIOSBundle(t, result.Application, "dev.ahdcode.test.contents", "Contents Test", false)
	checkIOSExecutable(t, filepath.Join(result.Application, "Contents_Test"), 7, []string{"arm64", "x86_64"})
	if output, err := exec.Command("codesign", "--verify", "--strict", result.Application).CombinedOutput(); err != nil {
		t.Fatalf("codesign --verify: %v\n%s", err, output)
	}
	executable, _ := os.ReadFile(filepath.Join(result.Application, "Contents_Test"))
	for _, unwanted := range []string{"AhdRunTestHook", "ahdcode-test-"} {
		if bytes.Contains(executable, []byte(unwanted)) {
			t.Errorf("the executable contains %q", unwanted)
		}
	}
}

// A device build compiles and links for iPhone and iPad (arm64, iOS 15);
// it is checked unsigned here because CI has no Apple signing identity.
// Signing with an identity and profile is covered by the release procedure.
func TestIOSDeviceLink(t *testing.T) {
	requireIOS(t)
	result := packageIOSTest(t, "gui_app.ahd", "Device Test", "dev.ahdcode.test.device", "ios-arm64",
		func(options *Options) { options.iosUnsigned = true; options.Release = true })
	if result.Application == "" || filepath.Ext(result.Application) != ".ipa" {
		t.Fatalf("packaging failed: %q\n%s", result.Application, diagnosticText(result))
	}
	reader, err := zip.OpenReader(result.Application)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	unpacked := t.TempDir()
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		target := filepath.Join(unpacked, file.Name)
		os.MkdirAll(filepath.Dir(target), 0o755)
		stream, _ := file.Open()
		data, _ := io.ReadAll(stream)
		stream.Close()
		os.WriteFile(target, data, 0o755)
	}
	bundle := filepath.Join(unpacked, "Payload", "Device_Test.app")
	checkIOSBundle(t, bundle, "dev.ahdcode.test.device", "Device Test", false)
	checkIOSExecutable(t, filepath.Join(bundle, "Device_Test"), 2, []string{"arm64"})
	plist := readPlist(t, filepath.Join(bundle, "Info.plist"))
	if platforms, _ := plist["CFBundleSupportedPlatforms"].([]any); len(platforms) != 1 || platforms[0] != "iPhoneOS" {
		t.Errorf("platforms %v", plist["CFBundleSupportedPlatforms"])
	}
	executable, _ := os.ReadFile(filepath.Join(bundle, "Device_Test"))
	for _, unwanted := range []string{"--ahdcode-trace", "AhdRunTestHook"} {
		if bytes.Contains(executable, []byte(unwanted)) {
			t.Errorf("a release executable contains %q", unwanted)
		}
	}
}

// A device build is refused without signing material, and a Simulator
// build cannot be a release.
func TestIOSPackageRules(t *testing.T) {
	dir := t.TempDir()
	console := filepath.Join(dir, "console.ahd")
	os.WriteFile(console, []byte("write(\"hello\")\n"), 0o600)
	for name, options := range map[string]Options{
		"unsigned device":   {Entry: console, Target: "ios-arm64"},
		"simulator release": {Entry: console, Target: "ios-simulator", Release: true},
		"unknown":           {Entry: console, Target: "ios-x64"},
		"android key":       {Entry: console, Target: "ios-simulator", Keystore: "k"},
		"identity android":  {Entry: console, Target: "android-arm64", SignIdentity: "x"},
		"identity desktop":  {Entry: console, Target: HostTarget(), SignIdentity: "x"},
		"underscore id":     {Entry: console, Target: "ios-simulator", AppID: "dev.example.ledger_app"},
	} {
		options.Output = filepath.Join(dir, "dist")
		if result := Package(options); result.Application != "" || diagnosticText(result) == "" {
			t.Errorf("%s: packaged %q", name, result.Application)
		}
	}
}

// ---------------------------------------------------------------------------
// The Simulator.

type simulator struct {
	t      *testing.T
	udid   string
	app    string // bundle id
	mu     sync.Mutex
	lines  []string
	seen   int
	stream *exec.Cmd
}

func (s *simulator) xcrun(args ...string) string {
	s.t.Helper()
	began := time.Now()
	output, err := exec.Command("xcrun", append([]string{"simctl"}, args...)...).CombinedOutput()
	// A slow Simulator service, not the application, is what a long simctl
	// call shows (finding I4); record it.
	if took := time.Since(began); took > 30*time.Second {
		s.t.Logf("simctl %s took %v", args[0], took.Round(time.Second))
	}
	if err != nil {
		s.t.Fatalf("simctl %v: %v\n%s", args, err, output)
	}
	return string(output)
}

func newSimulator(t *testing.T, app string) *simulator {
	t.Helper()
	if os.Getenv("AHDCODE_TEST_IOS_SIMULATOR") != "1" {
		t.Skip("set AHDCODE_TEST_IOS_SIMULATOR=1 to run applications in the iOS Simulator")
	}
	output, err := exec.Command("xcrun", "simctl", "list", "devices", "available", "--json").Output()
	if err != nil {
		t.Fatalf("simctl list: %v", err)
	}
	var listing struct {
		Devices map[string][]struct {
			UDID, Name, State string
		}
	}
	if err := json.Unmarshal(output, &listing); err != nil {
		t.Fatal(err)
	}
	var runtimes []string
	for runtime := range listing.Devices {
		if strings.Contains(runtime, "iOS") {
			runtimes = append(runtimes, runtime)
		}
	}
	sort.Strings(runtimes)
	s := &simulator{t: t, app: app}
	for index := len(runtimes) - 1; index >= 0 && s.udid == ""; index-- {
		for _, device := range listing.Devices[runtimes[index]] {
			if strings.HasPrefix(device.Name, "iPhone") {
				s.udid = device.UDID
				t.Logf("Simulator %s (%s, %s)", device.Name, runtimes[index], device.UDID)
				break
			}
		}
	}
	if s.udid == "" {
		t.Fatal("no iPhone Simulator is available")
	}
	exec.Command("xcrun", "simctl", "boot", s.udid).Run() // fails harmlessly when booted
	s.xcrun("bootstatus", s.udid, "-b")
	t.Cleanup(func() {
		began := time.Now()
		s.stop()
		exec.Command("xcrun", "simctl", "terminate", s.udid, s.app).Run()
		exec.Command("xcrun", "simctl", "uninstall", s.udid, s.app).Run()
		if took := time.Since(began); took > 30*time.Second {
			t.Logf("cleaning up the Simulator took %v", took.Round(time.Second))
		}
	})
	return s
}

func (s *simulator) install(app string) {
	s.t.Helper()
	exec.Command("xcrun", "simctl", "uninstall", s.udid, s.app).Run()
	s.xcrun("install", s.udid, app)
}

// launch starts the application with its output on a console: everything
// the program writes and the window loop's trace.
func (s *simulator) launch() {
	s.t.Helper()
	s.stop()
	command := exec.Command("xcrun", "simctl", "launch", "--console-pty", "--terminate-running-process", s.udid, s.app, "--ahdcode-trace")
	output, err := command.StdoutPipe()
	if err != nil {
		s.t.Fatal(err)
	}
	command.Stderr = command.Stdout
	if err := command.Start(); err != nil {
		s.t.Fatalf("simctl launch: %v", err)
	}
	s.t.Logf("%s launched %s", time.Now().UTC().Format("15:04:05.000"), s.app)
	s.mu.Lock()
	s.stream, s.lines, s.seen = command, nil, 0
	s.mu.Unlock()
	go func() {
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r")
			s.mu.Lock()
			s.lines = append(s.lines, line)
			s.mu.Unlock()
		}
	}()
}

// diagnose records why the application wrote nothing: whether its process
// runs, its own log and SpringBoard's launch messages for the last minutes,
// and any crash report it left.
func (s *simulator) diagnose() {
	s.t.Helper()
	run := func(args ...string) string {
		output, _ := exec.Command("xcrun", append([]string{"simctl"}, args...)...).CombinedOutput()
		return string(output)
	}
	var running []string
	for _, line := range strings.Split(run("spawn", s.udid, "launchctl", "list"), "\n") {
		if strings.Contains(line, s.app) {
			running = append(running, strings.TrimSpace(line))
		}
	}
	s.t.Logf("%s launchctl entries for %s: %v", time.Now().UTC().Format("15:04:05.000"), s.app, running)
	executable := ""
	if container := strings.TrimSpace(run("get_app_container", s.udid, s.app)); container != "" {
		executable = strings.TrimSuffix(filepath.Base(container), ".app")
	}
	predicate := `subsystem == "com.apple.runningboard" OR process == "SpringBoard" OR process == "` + executable + `"`
	logged := run("spawn", s.udid, "log", "show", "--last", "3m", "--style", "compact", "--predicate", predicate)
	lines := strings.Split(logged, "\n")
	var relevant []string
	for _, line := range lines {
		if executable != "" && strings.Contains(line, executable) || strings.Contains(line, s.app) {
			relevant = append(relevant, line)
		}
	}
	s.t.Logf("Simulator log about the application (last 3 minutes):\n%s", strings.Join(relevant[max(0, len(relevant)-120):], "\n"))
	home, _ := os.UserHomeDir()
	reports, _ := filepath.Glob(filepath.Join(home, "Library", "Logs", "DiagnosticReports", executable+"*"))
	for _, report := range reports {
		data, _ := os.ReadFile(report)
		s.t.Logf("crash report %s:\n%s", report, string(data[:min(len(data), 6000)]))
	}
}

func (s *simulator) stop() {
	s.mu.Lock()
	stream := s.stream
	s.stream = nil
	s.mu.Unlock()
	if stream != nil {
		stream.Process.Kill()
		stream.Wait()
	}
}

func (s *simulator) output() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.lines, "\n")
}

// expect waits for a line the program wrote, exactly.
func (s *simulator) expect(want string) {
	s.t.Helper()
	s.wait(want, func(line string) bool { return line == want })
}

// traced waits for a new line containing want and marks it seen.
func (s *simulator) traced(want string) {
	s.t.Helper()
	s.wait(want, func(line string) bool { return strings.Contains(line, want) })
}

func (s *simulator) wait(want string, match func(string) bool) {
	s.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		s.mu.Lock()
		for index := s.seen; index < len(s.lines); index++ {
			if match(s.lines[index]) {
				s.seen = index + 1
				s.mu.Unlock()
				s.t.Logf("console: %q", s.lines[index])
				return
			}
		}
		s.mu.Unlock()
		if time.Now().After(deadline) {
			s.diagnose()
			s.t.Fatalf("the application did not write %q; its console:\n%s", want, s.output())
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (s *simulator) screenshot() image.Image {
	s.t.Helper()
	path := filepath.Join(s.t.TempDir(), "screen.png")
	s.xcrun("io", s.udid, "screenshot", "--type=png", path)
	data, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatal(err)
	}
	picture, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		s.t.Fatal(err)
	}
	if dir := os.Getenv("AHDCODE_TEST_SCREENSHOT_DIR"); dir != "" {
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("ios-%d.png", time.Now().UnixNano())), data, 0o644)
	}
	return picture
}

// area finds a control by its color once two screenshots agree.
func (s *simulator) area(name string, color [3]uint8) image.Rectangle {
	s.t.Helper()
	var previous image.Rectangle
	for attempt := 0; attempt < 40; attempt++ {
		found, ok := find(s.screenshot(), color[0], color[1], color[2])
		if ok && found == previous {
			return found
		}
		previous = found
		time.Sleep(300 * time.Millisecond)
	}
	s.t.Fatalf("the %s control (%v) was not found steadily on screen", name, color)
	return image.Rectangle{}
}

// hook runs a test hook of the application (see iosTestHooks): the
// command goes into the application's temporary folder, and a Darwin
// notification makes the application read it.
func (s *simulator) hook(op string, values url.Values) {
	s.t.Helper()
	command := "ahdcode-test://" + op
	if len(values) > 0 {
		// Spaces as %20: the application reads the query with
		// NSURLComponents, which does not take "+" for a space.
		command += "?" + strings.ReplaceAll(values.Encode(), "+", "%20")
	}
	container := strings.TrimSpace(s.xcrun("get_app_container", s.udid, s.app, "data"))
	path := filepath.Join(container, "tmp", "ahdcode-test-command")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(command), 0o644); err != nil {
		s.t.Fatal(err)
	}
	s.xcrun("spawn", s.udid, "notifyutil", "-p", mobile.IOSTestNotification(s.app))
	s.traced("ime test " + op + " true")
}

func (s *simulator) tapAt(point image.Point) {
	s.t.Helper()
	s.hook("tap", url.Values{"x": {fmt.Sprint(point.X)}, "y": {fmt.Sprint(point.Y)}})
}

func (s *simulator) text(op, text string) {
	s.t.Helper()
	s.hook(op, url.Values{"text": {text}})
}

// The keyboard test application in the Simulator, through the text field
// the keyboard edits: Turkish letters, emoji, 26 letters in one go,
// composition and deletion arrive whole and in order; composing text is
// kept when the focus moves; the pause handler sees the text (D7, D10).
// Taps are synthetic (the test hook queues them as UIKit touches are).
func TestIOSSimulatorKeyboard(t *testing.T) {
	requireIOS(t)
	s := newSimulator(t, "dev.ahdcode.test.keyboard")
	result := packageIOSTest(t, "keyboard_app.ahd", "Keyboard Test", s.app, "ios-simulator",
		func(options *Options) { options.IOSTestHooks = true })
	if result.Application == "" {
		t.Fatalf("packaging failed:\n%s", diagnosticText(result))
	}
	s.install(result.Application)
	s.launch()
	s.expect("started")
	input := s.area("input", cyan)
	s.tapAt(image.Pt(input.Max.X-12, center(input).Y))
	s.traced("ime session for field")
	s.text("commit", "Ayşe Çığ 😀")
	s.text("burst", "abcdefghijklmnopqrstuvwxyz")
	s.text("compose", "xy")
	s.traced("ime composition 2 bytes")
	s.text("commit", " son") // replaces the composing "xy"
	s.hook("delete", url.Values{"text": {"2"}})
	s.tapAt(center(s.area("save", magenta)))
	s.expect("save 1 name=Ayşe Çığ 😀abcdefghijklmnopqrstuvwxyz s")
	s.expect("save 1 city=")

	city := s.area("city", yellow)
	s.tapAt(image.Pt(city.Max.X-12, center(city).Y))
	s.traced("ime session for field")
	s.text("commit", "Kon")
	s.text("compose", "ya")
	s.traced("ime composition 2 bytes")
	s.tapAt(image.Pt(input.Max.X-12, center(input).Y))
	s.traced("ime session for field")
	s.tapAt(center(s.area("save", magenta)))
	s.expect("save 2 city=Konya")

	s.tapAt(image.Pt(input.Max.X-12, center(input).Y))
	s.traced("ime session for field")
	s.text("compose", "ö")
	s.xcrun("launch", s.udid, "com.apple.Preferences")
	s.expect("paused 1 name=Ayşe Çığ 😀abcdefghijklmnopqrstuvwxyz sö")
	s.xcrun("launch", s.udid, s.app)
	s.expect("resumed")
	s.tapAt(center(s.area("save", magenta)))
	s.expect("save 3 name=Ayşe Çığ 😀abcdefghijklmnopqrstuvwxyz sö")
}

// Rows committed to SQLite in the application's private folder survive the
// process being ended.
func TestIOSSimulatorSQLite(t *testing.T) {
	requireIOS(t)
	s := newSimulator(t, "dev.ahdcode.test.sqlite")
	result := packageIOSTest(t, "sqlite_app.ahd", "SQLite Test", s.app, "ios-simulator",
		func(options *Options) { options.IOSTestHooks = true })
	if result.Application == "" {
		t.Fatalf("packaging failed:\n%s", diagnosticText(result))
	}
	s.install(result.Application)
	s.launch()
	s.expect("rows 0")
	add := s.area("add", magenta)
	s.tapAt(center(add))
	s.expect("added 1")
	s.tapAt(center(add))
	s.expect("added 2")
	s.xcrun("terminate", s.udid, s.app)
	s.launch()
	s.expect("rows 2")
	container := strings.TrimSpace(s.xcrun("get_app_container", s.udid, s.app, "data"))
	if _, err := os.Stat(filepath.Join(container, "Library", "Application Support", "notes.db")); err != nil {
		t.Errorf("notes.db is not in the application's private Application Support folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(container, "Documents", "notes.db")); err == nil {
		t.Error("notes.db is in Documents, which the Files app can show")
	}
}
