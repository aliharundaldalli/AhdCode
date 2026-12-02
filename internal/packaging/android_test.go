package packaging

import (
	"ahdcode/internal/mobile"
	"archive/zip"
	"bytes"
	"crypto/rand"
	"debug/elf"
	"encoding/hex"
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
		"no window":          {Entry: console, Target: "android-arm64"},
		"unknown target":     {Entry: console, Target: "android-mips"},
		"desktop flags":      {Entry: console, Target: "android-arm64", Web: true},
		"bad id":             {Entry: console, Target: "android-arm64", AppID: "notes"},
		"id on desktop":      {Entry: console, Target: HostTarget(), AppID: "dev.x.y"},
		"unknown format":     {Entry: console, Target: "android-arm64", Format: "zip"},
		"key, no release":    {Entry: console, Target: "android-arm64", Keystore: "upload.jks", KeyAlias: "upload"},
		"release, no key":    {Entry: console, Target: "android-arm64", Release: true},
		"debug bundle":       {Entry: console, Target: "android-arm64", Format: "aab"},
		"release hooks":      {Entry: console, Target: "android-arm64", Release: true, Keystore: console, KeyAlias: "upload", AndroidTestHooks: true},
		"release on desktop": {Entry: console, Target: HostTarget(), Release: true},
	} {
		options.Output = filepath.Join(dir, "dist")
		result := Package(options)
		text := diagnosticText(result)
		if result.Application != "" || text == "" {
			t.Errorf("%s: packaged %q with diagnostics %q", name, result.Application, text)
			continue
		}
		want := map[string]string{
			"no window":          "needs a GUI Window or a Graphics Canvas",
			"unknown target":     "unknown Android target",
			"desktop flags":      "do not apply to Android",
			"bad id":             "cannot be an Android application id",
			"id on desktop":      "apply only to Android and iOS targets",
			"unknown format":     "unknown --format",
			"key, no release":    "add --release",
			"release, no key":    "needs --keystore",
			"debug bundle":       "needs --release",
			"release hooks":      "test hooks cannot be built into a release",
			"release on desktop": "apply only to Android and iOS targets",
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
// asks for no permission, and the signature verifies. A debug APK is
// debuggable and signed with the debug key.
func TestAndroidAPKContents(t *testing.T) {
	apk := buildTestAPK(t, "gui_app.ahd", "Contents Test", "dev.ahdcode.test.contents", "android-arm64,android-x64")
	checkAndroidAPK(t, apk, "dev.ahdcode.test.contents", "Contents Test", false)
	if certificate := apkCertificate(t, apk); !strings.Contains(certificate, "CN=Android Debug") {
		t.Errorf("a debug APK is not signed with the debug key:\n%s", certificate)
	}
}

// checkAndroidAPK checks an APK's contents, manifest, signature and
// alignment; release says whether it must be a release package.
func checkAndroidAPK(t *testing.T, apk, appID, label string, release bool) {
	t.Helper()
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
				t.Error("the APK carries the input method test hook")
			}
			if release && bytes.Contains(dex, []byte("ahdcode_trace")) {
				t.Error("a release APK carries the trace switch")
			}
		}
		if strings.HasSuffix(file.Name, ".jar") || strings.Contains(file.Name, "ndk") || strings.HasSuffix(file.Name, ".keystore") ||
			strings.HasSuffix(file.Name, ".jks") || strings.HasSuffix(file.Name, ".go") {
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
	for _, want := range []string{"package: name='" + appID + "' versionCode='1' versionName='1.0'",
		"minSdkVersion:'23'", "application-label:'" + label + "'", "launchable-activity: name='" + appID + ".MainActivity'",
		"native-code: 'arm64-v8a' 'x86_64'"} {
		if !strings.Contains(string(badging), want) {
			t.Errorf("badging lacks %q:\n%s", want, badging)
		}
	}
	if strings.Contains(string(badging), "uses-permission") {
		t.Errorf("the application asks for a permission:\n%s", badging)
	}
	if debuggable := strings.Contains(string(badging), "application-debuggable"); debuggable == release {
		t.Errorf("debuggable %v in a package with release %v:\n%s", debuggable, release, badging)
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

// apkCertificate is apksigner's description of an APK's signer.
func apkCertificate(t *testing.T, apk string) string {
	t.Helper()
	signer := filepath.Join(androidTestTools(t), "apksigner")
	if runtime.GOOS == "windows" {
		signer += ".bat"
	}
	output, err := exec.Command(signer, "verify", "--print-certs", apk).CombinedOutput()
	if err != nil {
		t.Fatalf("apksigner verify --print-certs: %v\n%s", err, output)
	}
	return string(output)
}

// releaseKey makes a throwaway release key for one test, in the test's own
// temporary folder, with a random password in the environment variables
// AhdCode reads. No key is ever stored in the repository.
func releaseKey(t *testing.T) (keystore, alias string) {
	t.Helper()
	random := make([]byte, 18)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	password := hex.EncodeToString(random)
	t.Setenv(mobile.KeystorePasswordVariable, password)
	t.Setenv(mobile.KeyPasswordVariable, password)
	keystore, alias = filepath.Join(t.TempDir(), "release.p12"), "release"
	keytool := "keytool"
	if home := os.Getenv("JAVA_HOME"); home != "" {
		keytool = filepath.Join(home, "bin", "keytool")
	}
	command := exec.Command(keytool, "-genkeypair", "-keystore", keystore, "-storetype", "PKCS12",
		"-storepass:env", mobile.KeystorePasswordVariable, "-keypass:env", mobile.KeyPasswordVariable,
		"-alias", alias, "-keyalg", "RSA", "-keysize", "3072", "-validity", "2",
		"-dname", "CN=AhdCode Test Release, O=AhdCode Tests")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("keytool: %v\n%s", err, output)
	}
	return keystore, alias
}

func packageRelease(t *testing.T, format, keystore, alias string) Result {
	t.Helper()
	entry, err := filepath.Abs(filepath.Join("testdata", "android", "gui_app.ahd"))
	if err != nil {
		t.Fatal(err)
	}
	return Package(Options{Entry: entry, Name: "Release Test", Output: t.TempDir(), Target: "android-arm64,android-x64",
		AppID: "dev.ahdcode.test.release", Release: true, Keystore: keystore, KeyAlias: alias, Format: format})
}

// A release APK is signed with the release key (never the debug key), is
// not debuggable, and carries neither test hooks nor the trace switch; the
// contents checks are those of every APK. Without the password in the
// environment, or with test hooks, no release is built.
func TestAndroidReleaseAPK(t *testing.T) {
	if os.Getenv("AHDCODE_TEST_ANDROID") != "1" {
		t.Skip("set AHDCODE_TEST_ANDROID=1 with the Android SDK and NDK installed (see `ahdcode doctor mobile`)")
	}
	keystore, alias := releaseKey(t)
	// The build's temporary folders (sources, unsigned APK) are removed.
	temporary := t.TempDir()
	t.Setenv("TMPDIR", temporary)
	result := packageRelease(t, "apk", keystore, alias)
	if result.Application == "" {
		t.Fatalf("release packaging failed:\n%s", diagnosticText(result))
	}
	if entries, _ := os.ReadDir(temporary); len(entries) != 0 {
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "ahdcode-") {
				t.Errorf("the build left %s in the temporary folder", entry.Name())
			}
		}
	}
	checkAndroidAPK(t, result.Application, "dev.ahdcode.test.release", "Release Test", true)
	certificate := apkCertificate(t, result.Application)
	if !strings.Contains(certificate, "CN=AhdCode Test Release") || strings.Contains(certificate, "Android Debug") {
		t.Errorf("signed by:\n%s", certificate)
	}
	t.Setenv(mobile.KeystorePasswordVariable, "")
	if refused := packageRelease(t, "apk", keystore, alias); refused.Application != "" ||
		!strings.Contains(diagnosticText(refused), mobile.KeystorePasswordVariable) {
		t.Fatalf("a release without the password: %q\n%s", refused.Application, diagnosticText(refused))
	}
}

// An App Bundle for Google Play: signed with the upload key by jarsigner,
// accepted by bundletool, holding the base module's manifest, code and both
// native libraries; the universal APK bundletool makes from it passes the
// same checks as a release APK.
func TestAndroidAppBundle(t *testing.T) {
	if os.Getenv("AHDCODE_TEST_ANDROID") != "1" {
		t.Skip("set AHDCODE_TEST_ANDROID=1 with the Android SDK and NDK installed (see `ahdcode doctor mobile`)")
	}
	bundletool := os.Getenv("AHDCODE_BUNDLETOOL")
	if bundletool == "" {
		if os.Getenv("AHDCODE_TEST_ANDROID_BUNDLE") == "1" {
			t.Fatal("AHDCODE_TEST_ANDROID_BUNDLE=1 but AHDCODE_BUNDLETOOL is not set")
		}
		t.Skip("set AHDCODE_BUNDLETOOL to bundletool-all-<version>.jar to build App Bundles")
	}
	keystore, alias := releaseKey(t)
	result := packageRelease(t, "aab", keystore, alias)
	if result.Application == "" || filepath.Ext(result.Application) != ".aab" {
		t.Fatalf("bundle packaging failed: %q\n%s", result.Application, diagnosticText(result))
	}
	reader, err := zip.OpenReader(result.Application)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	signature := false
	for _, file := range reader.File {
		seen[file.Name] = true
		if strings.HasPrefix(file.Name, "META-INF/") && (strings.HasSuffix(file.Name, ".RSA") || strings.HasSuffix(file.Name, ".EC")) {
			signature = true
		}
		if strings.HasSuffix(file.Name, ".jks") || strings.HasSuffix(file.Name, ".p12") || strings.HasSuffix(file.Name, ".keystore") {
			t.Errorf("the bundle holds a key file %s", file.Name)
		}
	}
	reader.Close()
	for _, name := range []string{"BundleConfig.pb", "base/manifest/AndroidManifest.xml", "base/resources.pb", "base/dex/classes.dex",
		"base/lib/arm64-v8a/libgojni.so", "base/lib/x86_64/libgojni.so"} {
		if !seen[name] {
			t.Errorf("the bundle has no %s", name)
		}
	}
	if !signature {
		t.Error("the bundle has no signature block")
	}
	java := "java"
	if home := os.Getenv("JAVA_HOME"); home != "" {
		java = filepath.Join(home, "bin", "java")
	}
	apks := filepath.Join(t.TempDir(), "universal.apks")
	// bundletool takes passwords only as pass: or file:; a private file in
	// the test's temporary folder keeps the password off the command line.
	passwordFile := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(passwordFile, []byte(os.Getenv(mobile.KeystorePasswordVariable)), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(java, "-jar", bundletool, "build-apks", "--bundle="+result.Application, "--output="+apks,
		"--mode=universal", "--ks="+keystore, "--ks-key-alias="+alias,
		"--ks-pass=file:"+passwordFile, "--key-pass=file:"+passwordFile)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("bundletool build-apks: %v\n%s", err, output)
	}
	set, err := zip.OpenReader(apks)
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	universal := filepath.Join(t.TempDir(), "universal.apk")
	for _, file := range set.File {
		if file.Name == "universal.apk" {
			stream, _ := file.Open()
			data, _ := io.ReadAll(stream)
			stream.Close()
			os.WriteFile(universal, data, 0o600)
		}
	}
	checkAndroidAPK(t, universal, "dev.ahdcode.test.release", "Release Test", true)
	if certificate := apkCertificate(t, universal); strings.Contains(certificate, "Android Debug") {
		t.Errorf("the generated APK is signed with the debug key:\n%s", certificate)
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
