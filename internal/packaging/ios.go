package packaging

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"ahdcode/internal/build"
	"ahdcode/internal/diagnostics"
	"ahdcode/internal/mobile"
)

// isIOSTarget reports whether a --target value names iOS.
func isIOSTarget(target string) bool {
	_, ok := mobile.IOSTargets[target]
	return ok || strings.HasPrefix(target, "ios")
}

// packageIOS builds an iOS application: the program in-process, its GUI on
// one full-screen view. The Simulator target writes a .app signed ad hoc; a
// device target writes an .ipa signed with the given identity and profile.
func packageIOS(options Options, result Result) Result {
	fail := func(format string, arguments ...any) Result {
		result.Diagnostics = append(result.Diagnostics, diagnostics.Diagnostic{
			Code: "PKG001", Severity: diagnostics.SeverityError, Message: fmt.Sprintf(format, arguments...),
		})
		return result
	}
	if options.Web || options.Helpers != "" || options.Console {
		return fail("--web, --helpers and --console do not apply to iOS")
	}
	if options.Format != "" || options.Keystore != "" || options.KeyAlias != "" {
		return fail("--format, --keystore and --key-alias apply only to Android targets")
	}
	result.Target = options.Target
	appID := options.AppID
	if appID == "" {
		appID = mobile.DefaultBundleID(options.Name)
	}
	app := mobile.IOSApp{
		ID: appID, Label: options.Name, VersionCode: options.VersionCode, VersionName: options.VersionName,
		Target: options.Target, Release: options.Release, Identity: options.SignIdentity, Profile: options.ProvisioningProfile,
		TestHooks: options.IOSTestHooks, Unsigned: options.iosUnsigned,
	}
	if err := mobile.CheckIOSSigning(app); err != nil {
		return fail("%s", err.Error())
	}
	if !mobile.ValidBundleID(appID) {
		return fail("%q cannot be a bundle identifier; use two or more dot-separated names of letters, digits and hyphens, such as dev.ahdcode.app.notes", appID)
	}
	_, img, err := loadIcon(options.Icon)
	if err != nil {
		return fail("%s", err.Error())
	}
	if app.Icon, err = iosIcon(img); err != nil {
		return fail("the icon cannot be prepared: %v", err)
	}
	compiled := build.Compile(options.Entry)
	result.Diagnostics = append(result.Diagnostics, compiled.Diagnostics...)
	result.Files = compiled.Files
	if compiled.HasErrors() || compiled.Program == nil {
		return result
	}
	workspace, failures := build.NewMobileWorkspace(compiled.Program, "iOS")
	if len(failures) != 0 {
		result.Diagnostics = append(result.Diagnostics, failures...)
		return result
	}
	defer workspace.Close()
	goTool, _ := build.FindGoToolchain()
	tools, err := mobile.FindIOS(mobile.Host(runtime.GOOS, goTool), options.Target)
	if err != nil {
		return fail("%s", err.Error())
	}

	if err := os.MkdirAll(options.Output, 0o755); err != nil {
		return fail("the output folder %s cannot be created", options.Output)
	}
	// The Simulator's .app keeps the file-safe name it is installed under
	// (Go's iOS runtime cannot use a bundle path with spaces); an .ipa keeps
	// the given name, its bundle inside is file-safe.
	final := filepath.Join(options.Output, options.Name+".ipa")
	if options.Target == "ios-simulator" {
		final = filepath.Join(options.Output, mobile.ExecutableName(options.Name)+".app")
	}
	extension := filepath.Ext(final)
	if err := replaceableIOSOutput(final); err != nil {
		return fail("%s", err.Error())
	}
	work, err := os.MkdirTemp("", "ahdcode-ios-")
	if err != nil {
		return fail("no temporary folder for the iOS build: %v", err)
	}
	defer os.RemoveAll(work)

	bind := func(bindTarget, deploymentTarget, output string) (string, error) {
		if text, err := workspace.GoCommand(nil, "mod", "tidy"); err != nil {
			return text, err
		}
		if text, err := workspace.GoCommand(nil, "get", build.EbitenmobileModule); err != nil {
			return text, err
		}
		return workspace.GoCommand(nil, "run", strings.Split(build.EbitenmobileModule, "@")[0], "bind",
			"-target", bindTarget, "-iosversion", deploymentTarget, "-o", output, "./"+build.MobileEntryPackage)
	}
	staged := filepath.Join(work, "out"+extension)
	if err := mobile.BuildIOS(tools, app, bind, mobile.ExecRunner, filepath.Join(work, "build"), staged); err != nil {
		return fail("%s", err.Error())
	}
	if err := os.RemoveAll(final); err != nil {
		return fail("%s cannot be replaced: %v", final, err)
	}
	if err := os.Rename(staged, final); err != nil {
		if text, copyErr := mobile.ExecRunner("", nil, "ditto", staged, final); copyErr != nil {
			return fail("the application cannot be written to %s: %v %s", final, err, text)
		}
	}
	result.Application = final
	return result
}

// replaceableIOSOutput refuses to replace anything at final but an earlier
// iOS application: a .app folder with an Info.plist, or an .ipa file.
func replaceableIOSOutput(final string) error {
	info, err := os.Lstat(final)
	if err != nil {
		return nil
	}
	switch {
	case strings.HasSuffix(final, ".app") && info.IsDir():
		if _, err := os.Stat(filepath.Join(final, "Info.plist")); err == nil {
			return nil
		}
	case strings.HasSuffix(final, ".ipa") && info.Mode().IsRegular():
		return nil
	}
	return fmt.Errorf("%s exists and is not an iOS application; choose another --output or --name", final)
}

// iosIcon is the application icon as iOS requires it: 1024 pixels square
// and opaque (transparent areas become white).
func iosIcon(source image.Image) ([]byte, error) {
	scaled := resize(source, 1024)
	opaque := image.NewRGBA(scaled.Bounds())
	draw.Draw(opaque, opaque.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(opaque, opaque.Bounds(), scaled, image.Point{}, draw.Over)
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, opaque); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
