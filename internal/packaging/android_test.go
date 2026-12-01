package packaging

import (
	"archive/zip"
	"bytes"
	"debug/elf"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func diagnosticText(result Result) string {
	var parts []string
	for _, diagnostic := range result.Diagnostics {
		parts = append(parts, diagnostic.Code+" "+diagnostic.Message)
	}
	return strings.Join(parts, "\n")
}

// What an Android package refuses is decided before any Android tool is
// needed, so these hold on every computer.
func TestAndroidPackageRules(t *testing.T) {
	dir := t.TempDir()
	console := filepath.Join(dir, "console.ahd")
	os.WriteFile(console, []byte("write(\"hello\")\n"), 0o600)
	for name, options := range map[string]Options{
		"no window":      {Entry: console, Target: "android-arm64"},
		"unknown target": {Entry: console, Target: "android-mips"},
		"desktop flags":  {Entry: console, Target: "android-arm64", Web: true},
		"bad id":         {Entry: console, Target: "android-arm64", AppID: "notes"},
		"id on desktop":  {Entry: console, Target: HostTarget(), AppID: "dev.x.y"},
	} {
		options.Output = filepath.Join(dir, "dist")
		result := Package(options)
		text := diagnosticText(result)
		if result.Application != "" || text == "" {
			t.Errorf("%s: packaged %q with diagnostics %q", name, result.Application, text)
			continue
		}
		want := map[string]string{
			"no window":      "needs a GUI Window or a Graphics Canvas",
			"unknown target": "unknown Android target",
			"desktop flags":  "do not apply to Android",
			"bad id":         "cannot be an Android application id",
			"id on desktop":  "apply only to Android targets",
		}[name]
		if !strings.Contains(text, want) {
			t.Errorf("%s: %q lacks %q", name, text, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "dist")); err == nil {
		entries, _ := os.ReadDir(filepath.Join(dir, "dist"))
		if len(entries) != 0 {
			t.Errorf("a refused package left files: %v", entries)
		}
	}
}

// A program that needs a helper process cannot be an Android application.
func TestAndroidPackageRefusesHelperModules(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "numeric.ahd")
	os.WriteFile(entry, []byte("bring GUI\nbring Numeric\nfrom GUI bring Window\nwindow: Window := GUI.window()\na := Numeric.matrix([[2, 1], [1, 3]])\nb := Numeric.vector([3, 5])\nwrite(a.solve(b))\nwindow.wait()\n"), 0o600)
	result := Package(Options{Entry: entry, Target: "android-arm64", Output: filepath.Join(dir, "dist")})
	if text := diagnosticText(result); result.Application != "" || !strings.Contains(text, "an Android application cannot use this program") || !strings.Contains(text, "Numeric") {
		t.Fatalf("Numeric program: %q %q", result.Application, text)
	}
}

// buildTestAPK packages one of the Android test programs; it needs the
// Android toolchain and the Go module proxy (AHDCODE_TEST_ANDROID=1).
func buildTestAPK(t *testing.T, program, name, appID, targets string) string {
	t.Helper()
	if os.Getenv("AHDCODE_TEST_ANDROID") != "1" {
		t.Skip("set AHDCODE_TEST_ANDROID=1 with the Android SDK and NDK installed (see `ahdcode doctor mobile`)")
	}
	entry, err := filepath.Abs(filepath.Join("testdata", "android", program))
	if err != nil {
		t.Fatal(err)
	}
	output := t.TempDir()
	if keep := os.Getenv("AHDCODE_TEST_APK_DIR"); keep != "" {
		output = keep
	}
	// Device tests drive the input method through the test hook; the
	// contents test checks an APK built exactly as users build it.
	result := Package(Options{Entry: entry, Name: name, Output: output, Target: targets, AppID: appID,
		AndroidTestHooks: os.Getenv("AHDCODE_TEST_ANDROID_DEVICE") == "1"})
	if result.Application == "" {
		t.Fatalf("packaging %s failed:\n%s", program, diagnosticText(result))
	}
	return result.Application
}

// The APK holds the program's native library for each requested ABI and
// nothing of the Android SDK or NDK: the library needs only libraries every
// Android device has, its segments are aligned for 16 KiB pages, and it is
// stored page-aligned in the APK. The manifest names the application and
// asks for no permission, and the signature verifies.
func TestAndroidAPKContents(t *testing.T) {
	apk := buildTestAPK(t, "gui_app.ahd", "Contents Test", "dev.ahdcode.test.contents", "android-arm64,android-x64")
	reader, err := zip.OpenReader(apk)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	want := map[string]elf.Machine{"lib/arm64-v8a/libgojni.so": elf.EM_AARCH64, "lib/x86_64/libgojni.so": elf.EM_X86_64}
	system := map[string]bool{"libc.so": true, "libdl.so": true, "libm.so": true, "liblog.so": true,
		"libandroid.so": true, "libEGL.so": true, "libGLESv2.so": true}
	seen := map[string]bool{}
	for _, file := range reader.File {
		seen[file.Name] = true
		if strings.HasPrefix(file.Name, "lib/") {
			machine, ok := want[file.Name]
			if !ok {
				t.Errorf("unexpected native file %s", file.Name)
				continue
			}
			if file.Method != zip.Store {
				t.Errorf("%s is compressed", file.Name)
			}
			offset, err := file.DataOffset()
			if err != nil || offset%16384 != 0 {
				t.Errorf("%s starts at %d, not on a 16 KiB page", file.Name, offset)
			}
			stream, _ := file.Open()
			data, _ := io.ReadAll(stream)
			stream.Close()
			library, err := elf.NewFile(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("%s: %v", file.Name, err)
			}
			if library.Machine != machine {
				t.Errorf("%s is for %v", file.Name, library.Machine)
			}
			needed, _ := library.ImportedLibraries()
			for _, name := range needed {
				if !system[name] {
					t.Errorf("%s needs %s, which is not an Android system library", file.Name, name)
				}
			}
			for _, program := range library.Progs {
				if program.Type == elf.PT_LOAD && program.Align < 16384 {
					t.Errorf("%s has a LOAD segment aligned to %d", file.Name, program.Align)
				}
			}
		}
		if file.Name == "classes.dex" {
			stream, _ := file.Open()
			dex, _ := io.ReadAll(stream)
			stream.Close()
			if bytes.Contains(dex, []byte("IME_TEST")) {
				t.Error("a release APK carries the input method test hook")
			}
		}
		if strings.HasSuffix(file.Name, ".jar") || strings.Contains(file.Name, "ndk") || strings.HasSuffix(file.Name, ".keystore") {
			t.Errorf("unexpected file %s", file.Name)
		}
	}
	for _, name := range []string{"AndroidManifest.xml", "classes.dex", "resources.arsc", "lib/arm64-v8a/libgojni.so", "lib/x86_64/libgojni.so"} {
		if !seen[name] {
			t.Errorf("the APK has no %s", name)
		}
	}
	tools := androidTestTools(t)
	badging, err := exec.Command(filepath.Join(tools, "aapt2"), "dump", "badging", apk).CombinedOutput()
	if err != nil {
		t.Fatalf("aapt2 dump: %v\n%s", err, badging)
	}
	for _, want := range []string{"package: name='dev.ahdcode.test.contents' versionCode='1' versionName='1.0'",
		"minSdkVersion:'23'", "application-label:'Contents Test'", "launchable-activity: name='dev.ahdcode.test.contents.MainActivity'",
		"native-code: 'arm64-v8a' 'x86_64'"} {
		if !strings.Contains(string(badging), want) {
			t.Errorf("badging lacks %q:\n%s", want, badging)
		}
	}
	if strings.Contains(string(badging), "uses-permission") {
		t.Errorf("the application asks for a permission:\n%s", badging)
	}
	signer := filepath.Join(tools, "apksigner")
	if runtime.GOOS == "windows" {
		signer += ".bat"
	}
	if output, err := exec.Command(signer, "verify", "--min-sdk-version", "23", apk).CombinedOutput(); err != nil {
		t.Fatalf("apksigner verify: %v\n%s", err, output)
	}
	if output, err := exec.Command(filepath.Join(tools, "zipalign"), "-c", "-P", "16", "4", apk).CombinedOutput(); err != nil {
		t.Fatalf("zipalign -c: %v\n%s", err, output)
	}
}

// androidTestTools is the newest build-tools folder.
func androidTestTools(t *testing.T) string {
	t.Helper()
	sdk := os.Getenv("ANDROID_HOME")
	entries, err := os.ReadDir(filepath.Join(sdk, "build-tools"))
	if sdk == "" || err != nil || len(entries) == 0 {
		t.Fatal("ANDROID_HOME has no build-tools")
	}
	return filepath.Join(sdk, "build-tools", entries[len(entries)-1].Name())
}
