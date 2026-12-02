package packaging

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"ahdcode/internal/build"
	"ahdcode/internal/diagnostics"
	"ahdcode/internal/mobile"
)

// isAndroidTarget reports whether a --target value names Android: one
// Android target, or several joined by commas (one APK for all of them).
func isAndroidTarget(target string) bool {
	return strings.HasPrefix(target, "android-")
}

// androidTargets splits and checks a --target value.
func androidTargets(target string) ([]string, error) {
	var targets []string
	seen := map[string]bool{}
	for _, name := range strings.Split(target, ",") {
		name = strings.TrimSpace(name)
		if _, ok := mobile.AndroidTargets[name]; !ok {
			return nil, fmt.Errorf("unknown Android target %q; use android-arm64 (phones), android-x64 (the emulator), or both separated by a comma", name)
		}
		if !seen[name] {
			seen[name] = true
			targets = append(targets, name)
		}
	}
	return targets, nil
}

// packageAndroid builds an APK: the program in-process, its GUI on one
// full-screen view, signed with the given key or the Android debug key.
func packageAndroid(options Options, result Result) Result {
	fail := func(format string, arguments ...any) Result {
		result.Diagnostics = append(result.Diagnostics, diagnostics.Diagnostic{
			Code: "PKG001", Severity: diagnostics.SeverityError, Message: fmt.Sprintf(format, arguments...),
		})
		return result
	}
	if options.Web || options.Helpers != "" || options.Console {
		return fail("--web, --helpers and --console do not apply to Android")
	}
	extension := ".apk"
	switch options.Format {
	case "", "apk":
	case "aab":
		extension = ".aab"
	default:
		return fail("unknown --format %q; use apk or aab", options.Format)
	}
	if !options.Release && (options.Keystore != "" || options.KeyAlias != "") {
		return fail("--keystore and --key-alias sign a release; add --release")
	}
	if err := mobile.CheckSigning(mobile.AndroidApp{Release: options.Release, Bundle: extension == ".aab",
		Keystore: options.Keystore, KeyAlias: options.KeyAlias, KeystorePasswordEnv: mobile.KeystorePasswordVariable,
		TestHooks: options.AndroidTestHooks}); err != nil {
		return fail("%s", err.Error())
	}
	targets, err := androidTargets(options.Target)
	if err != nil {
		return fail("%s", err.Error())
	}
	result.Target = strings.Join(targets, ",")
	appID := options.AppID
	if appID == "" {
		appID = mobile.DefaultApplicationID(options.Name)
	}
	if !mobile.ValidApplicationID(appID) {
		return fail("%q cannot be an Android application id; use two or more dot-separated names such as dev.ahdcode.app.notes", appID)
	}
	iconBytes, _, err := loadIcon(options.Icon)
	if err != nil {
		return fail("%s", err.Error())
	}
	compiled := build.Compile(options.Entry)
	result.Diagnostics = append(result.Diagnostics, compiled.Diagnostics...)
	result.Files = compiled.Files
	if compiled.HasErrors() || compiled.Program == nil {
		return result
	}
	workspace, failures := build.NewMobileWorkspace(compiled.Program, "Android")
	if len(failures) != 0 {
		result.Diagnostics = append(result.Diagnostics, failures...)
		return result
	}
	defer workspace.Close()
	goTool, _ := build.FindGoToolchain()
	tools, err := mobile.FindAndroid(mobile.Host(runtime.GOOS, goTool))
	if err != nil {
		return fail("%s", err.Error())
	}

	if err := os.MkdirAll(options.Output, 0o755); err != nil {
		return fail("the output folder %s cannot be created", options.Output)
	}
	final := filepath.Join(options.Output, options.Name+extension)
	if info, err := os.Lstat(final); err == nil && !info.Mode().IsRegular() {
		return fail("%s exists and is not a file", final)
	}
	work, err := os.MkdirTemp("", "ahdcode-android-")
	if err != nil {
		return fail("no temporary folder for the Android build: %v", err)
	}
	defer os.RemoveAll(work)

	bind := func(goTargets []string, minSDK int, javaPackage, aar string, env []string) (string, error) {
		if output, err := workspace.GoCommand(nil, "mod", "tidy"); err != nil {
			return output, err
		}
		if output, err := workspace.GoCommand(nil, "get", build.EbitenmobileModule); err != nil {
			return output, err
		}
		return workspace.GoCommand(env, "run", strings.Split(build.EbitenmobileModule, "@")[0], "bind",
			"-target", strings.Join(goTargets, ","), "-androidapi", strconv.Itoa(minSDK),
			"-javapkg", javaPackage, "-o", aar, "./"+build.MobileEntryPackage)
	}
	staged := filepath.Join(work, "out"+extension)
	app := mobile.AndroidApp{
		ID: appID, Label: options.Name, VersionCode: options.VersionCode, VersionName: options.VersionName,
		Targets: targets, Icon: iconBytes, TestHooks: options.AndroidTestHooks,
		Release: options.Release, Bundle: extension == ".aab", Keystore: options.Keystore, KeyAlias: options.KeyAlias,
		KeystorePasswordEnv: mobile.KeystorePasswordVariable, KeyPasswordEnv: mobile.KeyPasswordVariable,
	}
	if err := mobile.BuildAPK(tools, app, bind, mobile.ExecRunner, work, staged); err != nil {
		return fail("%s", err.Error())
	}
	if err := placeAPK(final, staged); err != nil {
		return fail("the package cannot be written to %s: %v", final, err)
	}
	result.Application = final
	return result
}

// placeAPK copies the staged APK or App Bundle to final through a temporary
// file in the same folder. An existing final is replaced only when it is
// itself an APK or an App Bundle.
func placeAPK(final, staged string) error {
	if info, err := os.Lstat(final); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s exists and is not a file", final)
		}
		reader, err := zip.OpenReader(final)
		isAPK := false
		if err == nil {
			for _, file := range reader.File {
				if file.Name == "AndroidManifest.xml" || file.Name == "BundleConfig.pb" {
					isAPK = true
				}
			}
			reader.Close()
		}
		if !isAPK {
			return fmt.Errorf("%s exists and is not an Android package; choose another --output or --name", final)
		}
	}
	source, err := os.Open(staged)
	if err != nil {
		return err
	}
	defer source.Close()
	temporary, err := os.CreateTemp(filepath.Dir(final), ".ahdcode-apk-")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err := io.Copy(temporary, source); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Chmod(temporary.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), final)
}
