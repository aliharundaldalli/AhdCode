package mobile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// An iOS application is built the same way as an Android one, without an
// IDE project: Ebitengine's binding tool turns the program into an
// xcframework, a small Objective-C shell (generated here) hosts its view,
// and Xcode's command-line tools compile, link, sign and package it. All of
// it needs macOS with Xcode; nothing of Xcode goes into the application.

// IOSTargets are the package targets: a phone or tablet (arm64), or the
// iOS Simulator on this Mac.
var IOSTargets = map[string]struct {
	BindTarget string // ebitenmobile's -target
	SDK        string // xcrun --sdk
	Platform   string // CFBundleSupportedPlatforms
	Arches     []string
}{
	"ios-arm64": {"ios", "iphoneos", "iPhoneOS", []string{"arm64"}},
	// ebitenmobile accepts only "ios" (it loads packages for darwin only
	// under that name); its xcframework holds both the device and the
	// Simulator slices, and the build picks the Simulator one.
	"ios-simulator": {"ios", "iphonesimulator", "iPhoneSimulator", []string{"arm64", "x86_64"}},
}

// IOSDeploymentTarget is the oldest iOS AhdCode applications run on: the
// keyboard layout guide that keeps the screen above the keyboard is iOS 15.
const IOSDeploymentTarget = "15.0"

// IOSApp describes the application to build.
type IOSApp struct {
	ID          string // the bundle identifier, such as dev.ahdcode.app.notes
	Label       string // the name the home screen shows
	VersionCode int    // CFBundleVersion
	VersionName string // CFBundleShortVersionString
	Target      string // a key of IOSTargets
	Icon        []byte // a 1024x1024 opaque PNG
	// Release builds without the trace switch and test hooks; a device
	// build is signed with Identity (a code signing identity in the
	// keychain, such as "Apple Distribution: Example (TEAMID)") and
	// Profile (its provisioning profile). A Simulator build is signed ad
	// hoc and needs neither.
	Release  bool
	Identity string
	Profile  string
	// TestHooks adds the test-only command handler that drives the text
	// field and synthetic taps (see iosTestHooks); never in a release.
	TestHooks bool
	// Unsigned leaves a device build unsigned; only tests that check the
	// device link use it, and its output cannot be installed.
	Unsigned bool
}

// IOSToolchain is Xcode's command-line tools.
type IOSToolchain struct {
	Xcrun        string
	SDKVersion   string // of the target's SDK, for DTPlatformVersion
	Xcode        string // xcodebuild -version's first line
	XcodeVersion string // DTXcode, such as 1620
	XcodeBuild   string // DTXcodeBuild
}

// IOSBinder runs the binding tool for one target into an xcframework.
type IOSBinder func(bindTarget, deploymentTarget, output string) (string, error)

// FindIOS checks that this Mac can build for the target.
func FindIOS(env Environment, target string) (IOSToolchain, error) {
	known, ok := IOSTargets[target]
	if !ok {
		return IOSToolchain{}, fmt.Errorf("unknown iOS target %q; use ios-arm64 (iPhone and iPad) or ios-simulator", target)
	}
	if env.GOOS != "darwin" {
		return IOSToolchain{}, errors.New("iOS applications are built on macOS with Xcode")
	}
	tools := IOSToolchain{Xcrun: "xcrun"}
	version, err := env.Command("xcodebuild", "-version")
	if err != nil {
		return IOSToolchain{}, errors.New("xcodebuild was not found; install Xcode and run `sudo xcode-select -s /Applications/Xcode.app`")
	}
	lines := strings.Split(strings.TrimSpace(version), "\n")
	tools.Xcode = strings.TrimSpace(lines[0])
	if fields := strings.Fields(tools.Xcode); len(fields) == 2 {
		parts := strings.Split(fields[1], ".")
		for len(parts) < 3 {
			parts = append(parts, "0")
		}
		tools.XcodeVersion = parts[0] + parts[1] + parts[2]
		if len(tools.XcodeVersion) == 3 {
			tools.XcodeVersion = "0" + tools.XcodeVersion
		}
	}
	if len(lines) > 1 {
		tools.XcodeBuild = strings.TrimSpace(strings.TrimPrefix(lines[1], "Build version"))
	}
	sdk, err := env.Command("xcrun", "--sdk", known.SDK, "--show-sdk-version")
	if err != nil {
		return IOSToolchain{}, fmt.Errorf("Xcode has no %s SDK; install the iOS platform in Xcode's settings", known.SDK)
	}
	tools.SDKVersion = strings.TrimSpace(sdk)
	return tools, nil
}

// CheckIOSSigning refuses a device build that cannot be signed, and test
// hooks in a release.
func CheckIOSSigning(app IOSApp) error {
	known, ok := IOSTargets[app.Target]
	if !ok {
		return fmt.Errorf("unknown iOS target %q; use ios-arm64 (iPhone and iPad) or ios-simulator", app.Target)
	}
	if app.Release && app.TestHooks {
		return errors.New("test hooks cannot be built into a release")
	}
	if known.SDK == "iphonesimulator" {
		if app.Identity != "" || app.Profile != "" {
			return errors.New("a Simulator build is signed ad hoc; --sign-identity and --provisioning-profile are for ios-arm64")
		}
		if app.Release {
			return errors.New("a Simulator build cannot be a release; use --target ios-arm64")
		}
		return nil
	}
	if app.Unsigned {
		return nil
	}
	if app.Identity == "" || app.Profile == "" {
		return errors.New("an ios-arm64 build is signed for your devices or the App Store: give --sign-identity <identity in your keychain> and --provisioning-profile <file.mobileprovision> from your Apple developer account")
	}
	if info, err := os.Stat(app.Profile); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("the provisioning profile %s is not a readable file", app.Profile)
	}
	return nil
}

// BuildIOS binds the program, compiles and links the shell around it,
// assembles the .app bundle, signs it, and writes output: the .app itself
// for the Simulator, an .ipa for a device.
func BuildIOS(tools IOSToolchain, app IOSApp, bind IOSBinder, run Runner, work, output string) error {
	if err := CheckIOSSigning(app); err != nil {
		return err
	}
	if !ValidBundleID(app.ID) {
		return fmt.Errorf("%q cannot be a bundle identifier; use two or more dot-separated names such as dev.ahdcode.app.notes", app.ID)
	}
	if app.VersionCode <= 0 {
		app.VersionCode = 1
	}
	if app.VersionName == "" {
		app.VersionName = "1.0"
	}
	known := IOSTargets[app.Target]
	simulator := known.SDK == "iphonesimulator"

	// 1. The program, as an xcframework.
	framework := filepath.Join(work, "Ahdmobile.xcframework")
	if text, err := bind(known.BindTarget, IOSDeploymentTarget, framework); err != nil {
		return fmt.Errorf("binding the program for iOS failed:\n%s", strings.TrimSpace(text))
	}
	slice, err := frameworkSlice(framework, simulator)
	if err != nil {
		return err
	}

	// 2. The shell, compiled and linked with the program.
	bundle := filepath.Join(work, "Payload", executableName(app.Label)+".app")
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		return err
	}
	source := filepath.Join(work, "main.m")
	if err := os.WriteFile(source, []byte(iosMain(app.ID, app.TestHooks && !app.Release, app.Release)), 0o600); err != nil {
		return err
	}
	executable := filepath.Join(bundle, executableName(app.Label))
	versionFlag := "-mios-version-min=" + IOSDeploymentTarget
	if simulator {
		versionFlag = "-mios-simulator-version-min=" + IOSDeploymentTarget
	}
	compile := []string{"--sdk", known.SDK, "clang"}
	for _, arch := range known.Arches {
		compile = append(compile, "-arch", arch)
	}
	compile = append(compile, versionFlag, "-fobjc-arc", "-fmodules", "-O2", "-Wall",
		"-F", slice, "-framework", "Ahdmobile",
		"-framework", "UIKit", "-framework", "Foundation", "-framework", "CoreGraphics", "-framework", "QuartzCore",
		"-framework", "GLKit", "-framework", "OpenGLES", "-framework", "Metal", "-framework", "Security",
		"-framework", "AudioToolbox", "-framework", "AVFoundation", "-framework", "GameController", "-framework", "CoreHaptics",
		"-lresolv", "-dead_strip", "-o", executable, source)
	if text, err := run(work, nil, tools.Xcrun, compile...); err != nil {
		return fmt.Errorf("clang could not build the application:\n%s", strings.TrimSpace(text))
	}

	// 3. Info.plist and the icon.
	plist := filepath.Join(bundle, "Info.plist")
	if err := os.WriteFile(plist, []byte(iosInfoPlist(app, tools, known.Platform, known.SDK)), 0o644); err != nil {
		return err
	}
	if len(app.Icon) > 0 {
		if err := compileIcon(tools, app, run, work, bundle, known.SDK); err != nil {
			return err
		}
	}
	if text, err := run(work, nil, "plutil", "-lint", plist); err != nil {
		return fmt.Errorf("the application's Info.plist is invalid:\n%s", strings.TrimSpace(text))
	}

	// 4. Signature.
	switch {
	case simulator:
		if text, err := run(work, nil, "codesign", "--force", "--sign", "-", "--timestamp=none", bundle); err != nil {
			return fmt.Errorf("codesign could not sign the application:\n%s", strings.TrimSpace(text))
		}
	case app.Unsigned:
	default:
		if err := signDevice(app, run, work, bundle); err != nil {
			return err
		}
	}

	// 5. The output.
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return err
	}
	if simulator {
		if err := os.RemoveAll(output); err != nil {
			return err
		}
		if text, err := run(work, nil, "ditto", bundle, output); err != nil {
			return fmt.Errorf("the application cannot be copied to %s:\n%s", output, strings.TrimSpace(text))
		}
		return nil
	}
	if text, err := run(work, nil, "ditto", "-c", "-k", "--sequesterRsrc", "--keepParent",
		filepath.Join(work, "Payload"), output); err != nil {
		return fmt.Errorf("the .ipa cannot be written:\n%s", strings.TrimSpace(text))
	}
	return nil
}

// frameworkSlice is the framework folder inside the xcframework for a
// device or the Simulator.
func frameworkSlice(xcframework string, simulator bool) (string, error) {
	entries, err := os.ReadDir(xcframework)
	if err != nil {
		return "", fmt.Errorf("the binding tool wrote no xcframework: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(name, "ios-") || strings.HasSuffix(name, "-maccatalyst") {
			continue
		}
		if strings.HasSuffix(name, "-simulator") == simulator {
			return filepath.Join(xcframework, name), nil
		}
	}
	return "", fmt.Errorf("the xcframework has no %s slice", map[bool]string{true: "Simulator", false: "device"}[simulator])
}

// bundleIDPattern is Apple's rule for CFBundleIdentifier: letters, digits,
// hyphens and periods (no underscores), at least two parts.
var bundleIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)

// ValidBundleID reports whether id can be an iOS bundle identifier.
func ValidBundleID(id string) bool {
	return len(id) <= 155 && bundleIDPattern.MatchString(id)
}

// DefaultBundleID derives a bundle identifier from an application name, as
// DefaultApplicationID does for Android but with hyphens, which Apple
// allows, for the underscores it does not: "Ledger App" ->
// dev.ahdcode.app.ledger-app.
func DefaultBundleID(name string) string {
	return strings.ReplaceAll(DefaultApplicationID(name), "_", "-")
}

// IOSTestNotification is the Darwin notification that makes a test build
// run its pending test command: one per application, so tests never reach
// another installed test application.
func IOSTestNotification(id string) string { return id + ".ahdcode-test" }

// ExecutableName is the application's file-safe name: its executable and
// its bundle folder (Go's iOS runtime cannot use a bundle path with spaces).
func ExecutableName(label string) string { return executableName(label) }

// executableName keeps an application name usable as a file name.
func executableName(label string) string {
	var builder strings.Builder
	for _, r := range label {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			builder.WriteRune(r)
		case r == ' ' || r == '.':
			builder.WriteRune('_')
		}
	}
	if builder.Len() == 0 {
		return "App"
	}
	return builder.String()
}

func plistString(value string) string { return xmlAttribute(value) }

// iosInfoPlist describes the bundle. UILaunchScreen gives the application
// the whole screen (without it iOS shows it letterboxed); the scene-less
// application delegate in the shell owns the window.
func iosInfoPlist(app IOSApp, tools IOSToolchain, platform, sdk string) string {
	device := ""
	if platform == "iPhoneOS" {
		device += `
  <key>UIRequiredDeviceCapabilities</key>
  <array><string>arm64</string></array>`
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key><string>en</string>
  <key>CFBundleExecutable</key><string>` + plistString(executableName(app.Label)) + `</string>
  <key>CFBundleIdentifier</key><string>` + plistString(app.ID) + `</string>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>CFBundleName</key><string>` + plistString(app.Label) + `</string>
  <key>CFBundleDisplayName</key><string>` + plistString(app.Label) + `</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>` + plistString(app.VersionName) + `</string>
  <key>CFBundleVersion</key><string>` + strconv.Itoa(app.VersionCode) + `</string>
  <key>CFBundleSupportedPlatforms</key><array><string>` + platform + `</string></array>
  <key>DTPlatformName</key><string>` + sdk + `</string>
  <key>DTPlatformVersion</key><string>` + plistString(tools.SDKVersion) + `</string>
  <key>DTSDKName</key><string>` + sdk + plistString(tools.SDKVersion) + `</string>
  <key>DTXcode</key><string>` + plistString(tools.XcodeVersion) + `</string>
  <key>DTXcodeBuild</key><string>` + plistString(tools.XcodeBuild) + `</string>
  <key>LSRequiresIPhoneOS</key><true/>
  <key>MinimumOSVersion</key><string>` + IOSDeploymentTarget + `</string>
  <key>UIDeviceFamily</key><array><integer>1</integer><integer>2</integer></array>` + device + `
  <key>UILaunchScreen</key><dict/>
  <key>UIStatusBarStyle</key><string>UIStatusBarStyleDefault</string>
  <key>UISupportedInterfaceOrientations</key>
  <array>
    <string>UIInterfaceOrientationPortrait</string>
    <string>UIInterfaceOrientationLandscapeLeft</string>
    <string>UIInterfaceOrientationLandscapeRight</string>
  </array>
  <key>UISupportedInterfaceOrientations~ipad</key>
  <array>
    <string>UIInterfaceOrientationPortrait</string>
    <string>UIInterfaceOrientationPortraitUpsideDown</string>
    <string>UIInterfaceOrientationLandscapeLeft</string>
    <string>UIInterfaceOrientationLandscapeRight</string>
  </array>
  <key>ITSAppUsesNonExemptEncryption</key><false/>
</dict>
</plist>
`
}

// compileIcon turns the 1024-pixel icon into an asset catalog with actool,
// as Xcode does (the App Store requires one), and merges the icon keys
// actool reports into Info.plist.
func compileIcon(tools IOSToolchain, app IOSApp, run Runner, work, bundle, sdk string) error {
	set := filepath.Join(work, "Assets.xcassets", "AppIcon.appiconset")
	if err := os.MkdirAll(set, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(work, "Assets.xcassets", "Contents.json"), []byte(`{"info":{"author":"xcode","version":1}}`), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(set, "icon-1024.png"), app.Icon, 0o644); err != nil {
		return err
	}
	contents := `{"images":[{"filename":"icon-1024.png","idiom":"universal","platform":"ios","size":"1024x1024"}],"info":{"author":"xcode","version":1}}`
	if err := os.WriteFile(filepath.Join(set, "Contents.json"), []byte(contents), 0o644); err != nil {
		return err
	}
	partial := filepath.Join(work, "icon-info.plist")
	actool := []string{"actool", "--compile", bundle, "--platform", sdk, "--minimum-deployment-target", IOSDeploymentTarget,
		"--app-icon", "AppIcon", "--output-partial-info-plist", partial,
		"--target-device", "iphone", "--target-device", "ipad", "--output-format", "human-readable-text",
		filepath.Join(work, "Assets.xcassets")}
	if text, err := run(work, nil, tools.Xcrun, actool...); err != nil {
		return fmt.Errorf("actool could not compile the icon:\n%s", strings.TrimSpace(text))
	}
	for _, key := range []string{"CFBundleIcons", "CFBundleIcons~ipad"} {
		value := filepath.Join(work, key+".plist")
		if _, err := run(work, nil, "plutil", "-extract", key, "xml1", "-o", value, partial); err != nil {
			continue // actool reports only the keys the icon needs
		}
		if text, err := run(work, nil, "/usr/libexec/PlistBuddy", "-c", "Merge "+value+" "+key, filepath.Join(bundle, "Info.plist")); err != nil {
			// Merge into a new key: create it first.
			if _, err := run(work, nil, "/usr/libexec/PlistBuddy", "-c", "Add :"+key+" dict", filepath.Join(bundle, "Info.plist")); err != nil {
				return fmt.Errorf("the icon cannot be added to Info.plist:\n%s", strings.TrimSpace(text))
			}
			if text, err := run(work, nil, "/usr/libexec/PlistBuddy", "-c", "Merge "+value+" :"+key, filepath.Join(bundle, "Info.plist")); err != nil {
				return fmt.Errorf("the icon cannot be added to Info.plist:\n%s", strings.TrimSpace(text))
			}
		}
	}
	return nil
}

// signDevice embeds the provisioning profile and signs the bundle with the
// identity and the entitlements the profile grants.
func signDevice(app IOSApp, run Runner, work, bundle string) error {
	profile, err := os.ReadFile(app.Profile)
	if err != nil {
		return fmt.Errorf("the provisioning profile cannot be read: %v", err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "embedded.mobileprovision"), profile, 0o644); err != nil {
		return err
	}
	decoded := filepath.Join(work, "profile.plist")
	if text, err := run(work, nil, "security", "cms", "-D", "-i", app.Profile, "-o", decoded); err != nil {
		return fmt.Errorf("the provisioning profile cannot be decoded:\n%s", strings.TrimSpace(text))
	}
	entitlements := filepath.Join(work, "entitlements.plist")
	if text, err := run(work, nil, "plutil", "-extract", "Entitlements", "xml1", "-o", entitlements, decoded); err != nil {
		return fmt.Errorf("the provisioning profile has no entitlements:\n%s", strings.TrimSpace(text))
	}
	if text, err := run(work, nil, "codesign", "--force", "--sign", app.Identity, "--entitlements", entitlements,
		"--generate-entitlement-der", bundle); err != nil {
		return fmt.Errorf("codesign could not sign the application with %q:\n%s", app.Identity, strings.TrimSpace(text))
	}
	if text, err := run(work, nil, "codesign", "--verify", "--deep", "--strict", bundle); err != nil {
		return fmt.Errorf("the signed application does not verify:\n%s", strings.TrimSpace(text))
	}
	return nil
}
