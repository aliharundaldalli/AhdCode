package mobile

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestApplicationIDs(t *testing.T) {
	for id, valid := range map[string]bool{
		"dev.ahdcode.app.notes": true, "com.example.Ledger_2": true,
		"notes": false, "dev..notes": false, "dev.2notes": false, "dev.class.notes": false,
		"dev.notes.": false, ".dev.notes": false, "dev.not-es": false, "dev.ünlü": false,
	} {
		if ValidApplicationID(id) != valid {
			t.Errorf("ValidApplicationID(%q) = %v", id, !valid)
		}
	}
	for name, want := range map[string]string{
		"Ledger App": "dev.ahdcode.app.ledger_app",
		"hello":      "dev.ahdcode.app.hello",
		"2048":       "dev.ahdcode.app.app_2048",
		"class":      "dev.ahdcode.app.app_class",
		"Ayşe'nin":   "dev.ahdcode.app.ay_e_nin",
		"...":        "dev.ahdcode.app.app",
	} {
		got := DefaultApplicationID(name)
		if got != want || !ValidApplicationID(got) {
			t.Errorf("DefaultApplicationID(%q) = %q, want %q (valid)", name, got, want)
		}
	}
}

// The label is user text: it is escaped, and the manifest asks for no
// permission and keeps the application's data out of backups.
func TestManifestEscapesTheLabelAndAsksForNothing(t *testing.T) {
	manifest := androidManifest(AndroidApp{ID: "dev.ahdcode.app.x", Label: `A&B "<x>"`, VersionCode: 3, VersionName: "1.2"}, false)
	for _, want := range []string{`android:label="A&amp;B &quot;&lt;x&gt;&quot;"`, `android:versionCode="3"`,
		`android:allowBackup="false"`, `android:extractNativeLibs="false"`, `package="dev.ahdcode.app.x"`} {
		if !strings.Contains(manifest, want) {
			t.Errorf("manifest lacks %s:\n%s", want, manifest)
		}
	}
	if strings.Contains(manifest, "uses-permission") || strings.Contains(manifest, "android:icon") {
		t.Errorf("unexpected permission or icon:\n%s", manifest)
	}
	if !strings.Contains(manifest, `android:debuggable="true"`) {
		t.Errorf("a debug manifest is not debuggable:\n%s", manifest)
	}
	release := androidManifest(AndroidApp{ID: "dev.ahdcode.app.x", Label: "X", Release: true}, false)
	if !strings.Contains(release, `android:debuggable="false"`) || strings.Contains(release, `android:debuggable="true"`) {
		t.Errorf("a release manifest is debuggable:\n%s", release)
	}
}

// A release activity has neither the input method test hook nor the trace
// switch, even when hooks are asked for.
func TestReleaseActivityHasNoTestCode(t *testing.T) {
	debug := mainActivity("dev.ahdcode.app.x", false, false)
	for _, want := range []string{"ahdcode_trace", "dispatchTouchEvent", "startStallWatch", "window focus", "insets ime"} {
		if !strings.Contains(debug, want) {
			t.Fatalf("the debug activity lacks %q", want)
		}
	}
	for _, hooks := range []bool{false, true} {
		release := mainActivity("dev.ahdcode.app.x", hooks, true)
		for _, unwanted := range []string{"ahdcode_trace", "IME_TEST", "Ahdmobile.trace", "startInputMethodTestHook",
			"dispatchTouchEvent", "activity key ", "startStallWatch", "traceLine", "android.util.Log"} {
			if strings.Contains(release, unwanted) {
				t.Fatalf("release activity (hooks %v) contains %q", hooks, unwanted)
			}
		}
	}
}

// The activity reports every touch event to the window loop's queue,
// starts the program in its private folders before showing it, forwards the
// lifecycle and back gesture, and keeps the view in the safe area.
func TestActivityForwardsTheLifecycleAndKeepsTheSafeArea(t *testing.T) {
	source := mainActivity("dev.ahdcode.app.x", false, false)
	if strings.Contains(source, "IME_TEST") {
		t.Fatal("a release activity carries the input method test hook")
	}
	if hooked := mainActivity("dev.ahdcode.app.x", true, false); !strings.Contains(hooked, "\"android.permission.DUMP\"") || !strings.Contains(hooked, "dev.ahdcode.app.x.IME_TEST") {
		t.Fatal("the test hook is missing or not restricted")
	}
	order := []string{"class ScreenView extends EbitenView", "setDefaultFocusHighlightEnabled(false)", "Ahdmobile.touch(kind, id,", "!event.isSystem() && (!held.isEmpty() || !Ahdmobile.inputSettled())",
		"focus.dispatchKeyEvent(event)", "keyCode == android.view.KeyEvent.KEYCODE_BACK",
		"Ahdmobile.start(getFilesDir()", "new ScreenView(this)", "setOnApplyWindowInsetsListener",
		"WindowInsets.Type.systemBars()", "WindowInsets.Type.displayCutout()", "WindowInsets.Type.ime()",
		"Ahdmobile.onPause();", "view.suspendGame();", "view.resumeGame();", "Ahdmobile.onResume();", "Ahdmobile.back();"}
	position := 0
	for _, want := range order {
		index := strings.Index(source[position:], want)
		if index < 0 {
			t.Fatalf("activity lacks %q after position %d:\n%s", want, position, source)
		}
		position += index
	}
}

func writeZip(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, data := range files {
		stream, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		stream.Write(data)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadAARNeedsEveryRequestedABI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.aar")
	writeZip(t, path, map[string][]byte{"classes.jar": []byte("jar"), "jni/arm64-v8a/libgojni.so": []byte("elf"), "R.txt": nil})
	classes, libraries, err := readAAR(path, []string{"arm64-v8a"})
	if err != nil || string(classes) != "jar" || string(libraries["lib/arm64-v8a/libgojni.so"]) != "elf" || len(libraries) != 1 {
		t.Fatalf("readAAR: %q %v %v", classes, libraries, err)
	}
	if _, _, err := readAAR(path, []string{"arm64-v8a", "x86_64"}); err == nil || !strings.Contains(err.Error(), "x86_64") {
		t.Fatalf("a missing ABI was not reported: %v", err)
	}
}

// The APK keeps aapt2's entries, compresses the code, and stores the native
// libraries uncompressed so the platform can map them from the APK.
func TestAssembleAPKStoresNativeLibraries(t *testing.T) {
	dir := t.TempDir()
	base, output := filepath.Join(dir, "base.apk"), filepath.Join(dir, "out.apk")
	writeZip(t, base, map[string][]byte{"AndroidManifest.xml": []byte("m"), "resources.arsc": []byte("r")})
	if err := assembleAPK(base, output, []byte("dex"), map[string][]byte{"lib/arm64-v8a/libgojni.so": []byte("elf")}); err != nil {
		t.Fatal(err)
	}
	reader, err := zip.OpenReader(output)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	methods := map[string]uint16{}
	for _, file := range reader.File {
		methods[file.Name] = file.Method
	}
	if len(methods) != 4 || methods["classes.dex"] != zip.Deflate || methods["lib/arm64-v8a/libgojni.so"] != zip.Store {
		t.Fatalf("entries %v", methods)
	}
}

// BuildAPK runs the steps in order with the toolchain's programs, signs
// with the key it is given, and never asks the binder for an ABI that was
// not requested.
func TestBuildAPKRunsEveryStepInOrder(t *testing.T) {
	work := t.TempDir()
	keystore := filepath.Join(t.TempDir(), "release.jks")
	os.WriteFile(keystore, []byte("keystore"), 0o600)
	t.Setenv(KeystorePasswordVariable, "secret-value")
	tools := AndroidToolchain{SDK: "/sdk", NDK: "/sdk/ndk/28", BuildTools: "/sdk/build-tools/35.0.0",
		PlatformJar: "/sdk/platforms/android-35/android.jar", Platform: 35, Javac: "javac", Keytool: "keytool"}
	var bound []string
	bind := func(goTargets []string, minSDK int, javaPackage, aar string, env []string) (string, error) {
		bound = append(bound, strings.Join(goTargets, ","), javaPackage)
		if minSDK != DefaultMinSDK || !strings.Contains(strings.Join(env, " "), "ANDROID_NDK_HOME=/sdk/ndk/28") {
			t.Errorf("bind got min SDK %d, env %v", minSDK, env)
		}
		writeZip(t, aar, map[string][]byte{"classes.jar": []byte("jar"), "jni/arm64-v8a/libgojni.so": []byte("elf")})
		return "", nil
	}
	var steps []string
	certificates := "Signer #1 certificate DN: CN=Release, O=Example"
	run := func(dir string, env []string, name string, args ...string) (string, error) {
		steps = append(steps, filepath.Base(name)+" "+args[0])
		if filepath.Base(name) == "apksigner" && args[0] == "verify" {
			return certificates, nil
		}
		switch filepath.Base(name) {
		case "aapt2":
			if args[0] == "link" {
				writeZip(t, filepath.Join(work, "base.apk"), map[string][]byte{"AndroidManifest.xml": []byte("m")})
			}
		case "d8":
			os.WriteFile(filepath.Join(work, "dex", "classes.dex"), []byte("dex"), 0o600)
		case "zipalign":
			data, _ := os.ReadFile(args[len(args)-2])
			os.WriteFile(args[len(args)-1], data, 0o600)
		case "apksigner":
			if args[0] == "sign" {
				for index, arg := range args {
					if arg == "--ks" && args[index+1] != keystore {
						t.Errorf("signed with %s", args[index+1])
					}
					if strings.Contains(arg, "secret-value") {
						t.Errorf("a password is on the command line: %v", args)
					}
					if arg == "--ks-pass" && args[index+1] != "env:"+KeystorePasswordVariable {
						t.Errorf("keystore password given as %s", args[index+1])
					}
					if arg == "--out" {
						os.WriteFile(args[index+1], []byte("apk"), 0o600)
					}
				}
			}
		}
		return "", nil
	}
	app := AndroidApp{ID: "dev.ahdcode.app.x", Label: "X", Targets: []string{"android-arm64"}, Icon: []byte("png"),
		Release: true, Keystore: keystore, KeyAlias: "release", KeystorePasswordEnv: KeystorePasswordVariable}
	output := filepath.Join(work, "out", "X.apk")
	if err := BuildAPK(tools, app, bind, run, work, output); err != nil {
		t.Fatal(err)
	}
	if strings.Join(bound, " ") != "android/arm64 dev.ahdcode.app.x" {
		t.Fatalf("bound %v", bound)
	}
	want := "aapt2 compile|aapt2 link|javac --release|d8 --release|zipalign -f|apksigner sign|apksigner verify"
	if got := strings.Join(steps, "|"); got != want {
		t.Fatalf("steps\n%s\nwant\n%s", got, want)
	}
	if _, err := os.Stat(output); err != nil {
		t.Fatal(err)
	}
	steps = nil
	certificates = "Signer #1 certificate DN: CN=Android Debug, O=Android, C=US"
	if err := BuildAPK(tools, app, bind, run, work, output); err == nil || !strings.Contains(err.Error(), "debug certificate") {
		t.Fatalf("a release signed with a debug certificate was accepted: %v", err)
	}
	if _, err := os.Stat(output); err == nil {
		t.Fatal("the debug-signed release was left in place")
	}
	if err := BuildAPK(tools, AndroidApp{ID: "notes", Targets: []string{"android-arm64"}}, bind, run, work, output); err == nil {
		t.Fatal("an invalid application id was accepted")
	}
	if err := BuildAPK(tools, AndroidApp{ID: "dev.x.y", Targets: []string{"android-mips"}}, bind, run, work, output); err == nil {
		t.Fatal("an unknown target was accepted")
	}
}

func TestFindAndroidReportsWhatIsMissing(t *testing.T) {
	env := Environment{GOOS: "linux", Home: t.TempDir(), GoTool: "",
		Getenv:  func(string) string { return "" },
		Command: func(string, ...string) (string, error) { return "", os.ErrNotExist }}
	_, err := FindAndroid(env)
	if err == nil || !strings.Contains(err.Error(), "Android SDK") || !strings.Contains(err.Error(), "doctor mobile") {
		t.Fatalf("FindAndroid: %v", err)
	}
}

// A release needs a release key whose passwords come from the environment;
// test hooks and the debug key are refused; an App Bundle is release-only.
func TestCheckSigningRefusals(t *testing.T) {
	keystore := filepath.Join(t.TempDir(), "upload.jks")
	os.WriteFile(keystore, []byte("k"), 0o600)
	good := AndroidApp{Release: true, Keystore: keystore, KeyAlias: "upload", KeystorePasswordEnv: KeystorePasswordVariable}
	t.Setenv(KeystorePasswordVariable, "")
	if err := CheckSigning(good); err == nil || !strings.Contains(err.Error(), KeystorePasswordVariable) {
		t.Fatalf("no password: %v", err)
	}
	t.Setenv(KeystorePasswordVariable, "x")
	if err := CheckSigning(good); err != nil {
		t.Fatal(err)
	}
	cases := map[string]AndroidApp{
		"no keystore":  {Release: true, KeyAlias: "upload", KeystorePasswordEnv: KeystorePasswordVariable},
		"missing file": {Release: true, Keystore: keystore + ".gone", KeyAlias: "upload", KeystorePasswordEnv: KeystorePasswordVariable},
		"debug alias":  {Release: true, Keystore: keystore, KeyAlias: "androiddebugkey", KeystorePasswordEnv: KeystorePasswordVariable},
		"test hooks":   {Release: true, Keystore: keystore, KeyAlias: "upload", KeystorePasswordEnv: KeystorePasswordVariable, TestHooks: true},
		"debug bundle": {Bundle: true},
	}
	for name, app := range cases {
		if err := CheckSigning(app); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := CheckSigning(AndroidApp{}); err != nil {
		t.Fatalf("a debug build was refused: %v", err)
	}
}

// An App Bundle is linked in protocol buffer form, built by bundletool,
// signed by jarsigner with passwords from the environment, then verified
// and validated; the module holds manifest/, resources, dex/ and lib/.
func TestBuildBundleRunsEveryStepInOrder(t *testing.T) {
	work := t.TempDir()
	keystore := filepath.Join(t.TempDir(), "upload.jks")
	os.WriteFile(keystore, []byte("k"), 0o600)
	t.Setenv(KeystorePasswordVariable, "secret-value")
	tools := AndroidToolchain{SDK: "/sdk", NDK: "/sdk/ndk/28", BuildTools: "/sdk/build-tools/35.0.0",
		PlatformJar: "/sdk/platforms/android-35/android.jar", Platform: 35, Javac: "javac", Keytool: "keytool",
		Java: "java", Jarsigner: "jarsigner", Bundletool: "/tools/bundletool-all.jar"}
	bind := func(goTargets []string, minSDK int, javaPackage, aar string, env []string) (string, error) {
		writeZip(t, aar, map[string][]byte{"classes.jar": []byte("jar"), "jni/arm64-v8a/libgojni.so": []byte("elf"), "jni/x86_64/libgojni.so": []byte("elf64")})
		return "", nil
	}
	var steps []string
	var module []string
	run := func(dir string, env []string, name string, args ...string) (string, error) {
		step := filepath.Base(name) + " " + args[0]
		if filepath.Base(name) == "java" {
			step = "bundletool " + args[2]
		}
		steps = append(steps, step)
		for _, arg := range args {
			if strings.Contains(arg, "secret-value") {
				t.Errorf("a password is on the command line: %v", args)
			}
		}
		switch step {
		case "aapt2 link":
			if !strings.Contains(strings.Join(args, " "), "--proto-format") {
				t.Errorf("link without --proto-format: %v", args)
			}
			writeZip(t, filepath.Join(work, "base-proto.zip"), map[string][]byte{"AndroidManifest.xml": []byte("m"), "resources.pb": []byte("r"), "res/x.png": []byte("p"), "junk": nil})
		case "d8 --release":
			os.WriteFile(filepath.Join(work, "dex", "classes.dex"), []byte("dex"), 0o600)
		case "bundletool build-bundle":
			reader, err := zip.OpenReader(filepath.Join(work, "base-module.zip"))
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range reader.File {
				module = append(module, file.Name)
			}
			reader.Close()
			os.WriteFile(filepath.Join(work, "unsigned.aab"), []byte("aab"), 0o600)
		case "jarsigner -keystore":
			joined := strings.Join(args, " ")
			if !strings.Contains(joined, "-storepass:env "+KeystorePasswordVariable) {
				t.Errorf("jarsigner arguments %v", args)
			}
			os.WriteFile(args[len(args)-3], []byte("signed"), 0o600)
		case "jarsigner -verify":
			return "jar verified.", nil
		}
		return "", nil
	}
	app := AndroidApp{ID: "dev.ahdcode.app.x", Label: "X", Targets: []string{"android-arm64", "android-x64"},
		Release: true, Bundle: true, Keystore: keystore, KeyAlias: "upload", KeystorePasswordEnv: KeystorePasswordVariable}
	output := filepath.Join(work, "out", "X.aab")
	if err := BuildAPK(tools, app, bind, run, work, output); err != nil {
		t.Fatal(err)
	}
	want := "aapt2 link|javac --release|d8 --release|bundletool build-bundle|jarsigner -keystore|jarsigner -verify|bundletool validate"
	if got := strings.Join(steps, "|"); got != want {
		t.Fatalf("steps\n%s\nwant\n%s", got, want)
	}
	sort.Strings(module)
	if got := strings.Join(module, " "); got != "dex/classes.dex lib/arm64-v8a/libgojni.so lib/x86_64/libgojni.so manifest/AndroidManifest.xml res/x.png resources.pb" {
		t.Fatalf("module %s", got)
	}
	tools.Bundletool = ""
	if err := BuildAPK(tools, app, bind, run, work, output); err == nil || !strings.Contains(err.Error(), "AHDCODE_BUNDLETOOL") {
		t.Fatalf("a bundle without bundletool: %v", err)
	}
}
