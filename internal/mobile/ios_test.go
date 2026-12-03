package mobile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A Simulator build needs no signing material and cannot be a release; a
// device build needs an identity and a provisioning profile; test hooks are
// never in a release.
func TestIOSSigningRules(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "app.mobileprovision")
	os.WriteFile(profile, []byte("p"), 0o600)
	accepted := map[string]IOSApp{
		"simulator":       {Target: "ios-simulator"},
		"simulator hooks": {Target: "ios-simulator", TestHooks: true},
		"device":          {Target: "ios-arm64", Identity: "Apple Development: X", Profile: profile},
		"device release":  {Target: "ios-arm64", Identity: "Apple Distribution: X", Profile: profile, Release: true},
		"unsigned link":   {Target: "ios-arm64", Unsigned: true},
	}
	for name, app := range accepted {
		if err := CheckIOSSigning(app); err != nil {
			t.Errorf("%s refused: %v", name, err)
		}
	}
	refused := map[string]IOSApp{
		"unknown target":     {Target: "ios-x64"},
		"device unsigned":    {Target: "ios-arm64"},
		"no profile":         {Target: "ios-arm64", Identity: "Apple Development: X"},
		"missing profile":    {Target: "ios-arm64", Identity: "X", Profile: profile + ".gone"},
		"simulator identity": {Target: "ios-simulator", Identity: "X"},
		"simulator release":  {Target: "ios-simulator", Release: true},
		"release hooks":      {Target: "ios-arm64", Identity: "X", Profile: profile, Release: true, TestHooks: true},
	}
	for name, app := range refused {
		if err := CheckIOSSigning(app); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// Info.plist escapes the user's text, gives the application the whole
// screen, declares no permission and no URL scheme.
func TestIOSInfoPlist(t *testing.T) {
	tools := IOSToolchain{SDKVersion: "18.2", XcodeVersion: "1620", XcodeBuild: "16C5032a"}
	app := IOSApp{ID: "dev.ahdcode.app.x", Label: `A&B <x>`, VersionCode: 7, VersionName: "1.2"}
	plist := iosInfoPlist(app, tools, "iPhoneOS", "iphoneos")
	for _, want := range []string{"<key>CFBundleIdentifier</key><string>dev.ahdcode.app.x</string>",
		"<key>CFBundleDisplayName</key><string>A&amp;B &lt;x&gt;</string>", "<key>CFBundleVersion</key><string>7</string>",
		"<key>CFBundleShortVersionString</key><string>1.2</string>", "<key>MinimumOSVersion</key><string>15.0</string>",
		"<key>UILaunchScreen</key><dict/>", "<key>UIRequiredDeviceCapabilities</key>", "<key>DTPlatformVersion</key><string>18.2</string>",
		"<key>CFBundleExecutable</key><string>AB_x</string>"} {
		if !strings.Contains(plist, want) {
			t.Errorf("Info.plist lacks %s:\n%s", want, plist)
		}
	}
	for _, unwanted := range []string{"UsageDescription", "CFBundleURLTypes", "UIBackgroundModes"} {
		if strings.Contains(plist, unwanted) {
			t.Errorf("Info.plist has %s", unwanted)
		}
	}
	app.TestHooks = true
	if test := iosInfoPlist(app, tools, "iPhoneSimulator", "iphonesimulator"); strings.Contains(test, "CFBundleURLTypes") ||
		strings.Contains(test, "UIRequiredDeviceCapabilities") {
		t.Errorf("test Simulator plist:\n%s", test)
	}
	if IOSTestNotification("dev.ahdcode.x") != "dev.ahdcode.x.ahdcode-test" || ExecutableName("Keyboard Test") != "Keyboard_Test" {
		t.Error("test notification or executable name")
	}
}

// The shell reports touches and keeps the screen in the safe area above
// the keyboard, installs the text field before the program starts, keeps
// the private folder out of backups, and forwards pause and resume. A
// release has neither the trace switch nor the test hooks.
func TestIOSShell(t *testing.T) {
	debug := iosMain("dev.ahdcode.app.x", false, false)
	order := []string{"@interface AhdScreenController : AhdmobileEbitenViewController", "AhdmobileTouch(kind,",
		"[super touchesBegan:touches withEvent:event]", "safeAreaLayoutGuide", "keyboardLayoutGuide.topAnchor",
		"@interface AhdTextBridge : NSObject <AhdmobileTextInput", "AhdmobileTextState(_generation,",
		"- (void)start:(int64_t)generation text:(NSString*)text anchor:(int64_t)anchor caret:(int64_t)caret kind:(NSString*)kind",
		"- (void)select:(int64_t)generation anchor:(int64_t)anchor caret:(int64_t)caret",
		"- (void)stop:(int64_t)generation", "unmarkText", "AhdmobileTextAction(generation, @\"stopped\")",
		"NSURLIsExcludedFromBackupKey", "--ahdcode-trace", "AhdmobileSetTextInput(self.text);",
		"AhdmobileStart(support.path, NSTemporaryDirectory());", "AhdmobileOnPause();", "suspendGame", "resumeGame",
		"AhdmobileOnResume();", "beginBackgroundTaskWithExpirationHandler", "UIApplicationMain"}
	position := 0
	for _, want := range order {
		index := strings.Index(debug[position:], want)
		if index < 0 {
			t.Fatalf("shell lacks %q after position %d", want, position)
		}
		position += index
	}
	if strings.Contains(debug, "AhdRunTestHook") {
		t.Fatal("a build without test hooks has them")
	}
	if test := iosMain("dev.ahdcode.app.x", true, false); !strings.Contains(test, `CFSTR("dev.ahdcode.app.x.ahdcode-test")`) ||
		!strings.Contains(test, "AhdRunTestHook(AhdTestDelegate.root") {
		t.Fatal("the test hooks are missing")
	}
	for _, hooks := range []bool{false, true} {
		release := iosMain("dev.ahdcode.app.x", hooks, true)
		for _, unwanted := range []string{"--ahdcode-trace", "AhdmobileTrace", "AhdRunTestHook", "ahdcode-test", "openURL"} {
			if strings.Contains(release, unwanted) {
				t.Errorf("release shell (hooks %v) has %q", hooks, unwanted)
			}
		}
	}
}

func fakeXCFramework(t *testing.T, output string) {
	t.Helper()
	for _, slice := range []string{"ios-arm64", "ios-arm64_x86_64-simulator", "ios-arm64_x86_64-maccatalyst"} {
		if err := os.MkdirAll(filepath.Join(output, slice, "Ahdmobile.framework"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// BuildIOS binds, compiles against the right slice, writes Info.plist,
// compiles the icon, signs, and writes a .app for the Simulator or an .ipa
// for a device signed with the identity and the profile's entitlements.
func TestBuildIOSRunsEveryStepInOrder(t *testing.T) {
	tools := IOSToolchain{Xcrun: "xcrun", SDKVersion: "18.2", XcodeVersion: "1620", XcodeBuild: "16C5032a"}
	profile := filepath.Join(t.TempDir(), "app.mobileprovision")
	os.WriteFile(profile, []byte("profile"), 0o600)
	for _, target := range []string{"ios-simulator", "ios-arm64"} {
		work := t.TempDir()
		var bound string
		bind := func(bindTarget, deploymentTarget, output string) (string, error) {
			bound = bindTarget + " " + deploymentTarget
			fakeXCFramework(t, output)
			return "", nil
		}
		var steps []string
		var slice string
		run := func(dir string, env []string, name string, args ...string) (string, error) {
			step := filepath.Base(name)
			switch {
			case name == "xcrun" && args[0] == "--sdk":
				step += " " + args[1] + " clang"
				for index, arg := range args {
					if arg == "-F" {
						slice = filepath.Base(args[index+1])
					}
					if arg == "-o" {
						os.WriteFile(args[index+1], []byte("macho"), 0o755)
					}
				}
			case name == "xcrun":
				step += " " + args[0]
			case step == "codesign":
				step += " " + args[2]
			case step == "ditto":
				os.MkdirAll(args[len(args)-1], 0o755)
			}
			steps = append(steps, step)
			return "", nil
		}
		app := IOSApp{ID: "dev.ahdcode.app.x", Label: "Notes", Target: target, Icon: []byte("png")}
		output := filepath.Join(work, "out", "Notes.app")
		want := "xcrun iphonesimulator clang|xcrun actool|plutil|PlistBuddy|plutil|PlistBuddy|plutil|codesign -|ditto"
		if target == "ios-arm64" {
			app.Identity, app.Profile = "Apple Development: Example (TEAM)", profile
			output = filepath.Join(work, "out", "Notes.ipa")
			want = "xcrun iphoneos clang|xcrun actool|plutil|PlistBuddy|plutil|PlistBuddy|plutil|security|plutil|codesign Apple Development: Example (TEAM)|codesign --strict|ditto"
		}
		if err := BuildIOS(tools, app, bind, run, work, output); err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if got := strings.Join(steps, "|"); got != want {
			t.Errorf("%s steps\n%s\nwant\n%s", target, got, want)
		}
		wantBind, wantSlice := "ios 15.0", "ios-arm64_x86_64-simulator"
		if target == "ios-arm64" {
			wantBind, wantSlice = "ios 15.0", "ios-arm64"
			if data, _ := os.ReadFile(filepath.Join(work, "Payload", "Notes.app", "embedded.mobileprovision")); string(data) != "profile" {
				t.Errorf("the profile is not embedded")
			}
		}
		if bound != wantBind || slice != wantSlice {
			t.Errorf("%s bound %q with slice %q", target, bound, slice)
		}
		if _, err := os.Stat(filepath.Join(work, "Payload", "Notes.app", "Info.plist")); err != nil {
			t.Errorf("%s: no Info.plist", target)
		}
	}
	if err := BuildIOS(tools, IOSApp{ID: "notes", Target: "ios-simulator"}, nil, nil, t.TempDir(), "x.app"); err == nil {
		t.Error("an invalid bundle id was accepted")
	}
}

// Apple's bundle identifiers allow letters, digits, hyphens and periods; the
// default one is derived from the name without underscores.
func TestIOSBundleIDs(t *testing.T) {
	for _, id := range []string{"dev.ahdcode.app.notes", "com.example.my-app", "a.b", "dev.ahdcode.app.app-2026"} {
		if !ValidBundleID(id) {
			t.Errorf("%q refused", id)
		}
	}
	for _, id := range []string{"notes", "dev.ahdcode.app.ledger_app", "dev..x", ".dev.x", "dev.x.", "dev.ünlü.x", "dev x.y", ""} {
		if ValidBundleID(id) {
			t.Errorf("%q accepted", id)
		}
	}
	if got := DefaultBundleID("Ledger App"); got != "dev.ahdcode.app.ledger-app" || !ValidBundleID(got) {
		t.Errorf("default %q", got)
	}
	if err := BuildIOS(IOSToolchain{}, IOSApp{ID: "dev.ahdcode.app.ledger_app", Target: "ios-simulator"}, nil, nil, t.TempDir(), "x.app"); err == nil {
		t.Error("a bundle id with an underscore was built")
	}
}
