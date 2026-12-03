package mobile

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AndroidToolchain is what an Android build uses, found the way Doctor
// reports it.
type AndroidToolchain struct {
	SDK         string
	NDK         string
	BuildTools  string // the newest build-tools folder
	PlatformJar string // android.jar of the newest platform
	Platform    int
	Javac       string
	Keytool     string
	Java        string // runs bundletool
	Jarsigner   string // signs an App Bundle
	// Bundletool is Google's bundletool jar (AHDCODE_BUNDLETOOL), needed
	// only for App Bundles; AhdCode does not ship or fetch it.
	Bundletool string
}

// FindAndroid resolves the toolchain or explains, in the words `ahdcode
// doctor mobile` uses, what is missing. It changes nothing on the computer.
func FindAndroid(env Environment) (AndroidToolchain, error) {
	checks, ready := Doctor(env)
	if !ready {
		var missing []string
		for _, check := range checks {
			if check.Status == Missing && check.Name != "Xcode (iOS)" {
				missing = append(missing, check.Name+": "+check.Detail)
			}
		}
		return AndroidToolchain{}, fmt.Errorf("the Android toolchain is incomplete (run `ahdcode doctor mobile`):\n  %s", strings.Join(missing, "\n  "))
	}
	tools := AndroidToolchain{SDK: env.Getenv("ANDROID_HOME")}
	if tools.SDK == "" {
		tools.SDK = defaultSDK(env)
	}
	if root := env.Getenv("ANDROID_NDK_HOME"); root != "" {
		tools.NDK = root
	} else if version, ok := newestVersionDir(filepath.Join(tools.SDK, "ndk")); ok {
		tools.NDK = filepath.Join(tools.SDK, "ndk", version)
	}
	if version, ok := newestVersionDir(filepath.Join(tools.SDK, "build-tools")); ok {
		tools.BuildTools = filepath.Join(tools.SDK, "build-tools", version)
	}
	if level, ok := newestNumbered(filepath.Join(tools.SDK, "platforms"), "android-"); ok {
		tools.Platform = level
		tools.PlatformJar = filepath.Join(tools.SDK, "platforms", "android-"+strconv.Itoa(level), "android.jar")
	}
	tools.Javac, tools.Keytool, tools.Java, tools.Jarsigner = "javac", "keytool", "java", "jarsigner"
	if home := env.Getenv("JAVA_HOME"); home != "" {
		tools.Javac = filepath.Join(home, "bin", executable(env.GOOS, "javac"))
		tools.Keytool = filepath.Join(home, "bin", executable(env.GOOS, "keytool"))
		tools.Java = filepath.Join(home, "bin", executable(env.GOOS, "java"))
		tools.Jarsigner = filepath.Join(home, "bin", executable(env.GOOS, "jarsigner"))
	}
	tools.Bundletool = env.Getenv("AHDCODE_BUNDLETOOL")
	for _, required := range []string{tools.PlatformJar, tools.buildTool("aapt2"), tools.buildTool("zipalign")} {
		if !isFile(required) {
			return AndroidToolchain{}, fmt.Errorf("%s is missing from the Android SDK", required)
		}
	}
	return tools, nil
}

func defaultSDK(env Environment) string {
	switch env.GOOS {
	case "windows":
		return filepath.Join(env.Home, "AppData", "Local", "Android", "sdk")
	case "darwin":
		return filepath.Join(env.Home, "Library", "Android", "sdk")
	}
	return filepath.Join(env.Home, "Android", "Sdk")
}

// buildTool names a build-tools program. d8 and apksigner are scripts
// (.bat on Windows); aapt2 and zipalign are executables.
func (tools AndroidToolchain) buildTool(name string) string {
	if tools.BuildTools == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		if name == "d8" || name == "apksigner" {
			return filepath.Join(tools.BuildTools, name+".bat")
		}
		return filepath.Join(tools.BuildTools, name+".exe")
	}
	return filepath.Join(tools.BuildTools, name)
}

// AndroidTargets are the package targets and their Go target and ABI.
var AndroidTargets = map[string]struct{ GoTarget, ABI string }{
	"android-arm64": {"android/arm64", "arm64-v8a"},
	"android-x64":   {"android/amd64", "x86_64"},
}

// AndroidApp describes the application to build.
type AndroidApp struct {
	ID          string // the application id and Java package, such as dev.ahdcode.app.notes
	Label       string // the name the launcher shows
	VersionCode int
	VersionName string
	Targets     []string // keys of AndroidTargets, in order
	Icon        []byte   // a PNG for the launcher; none uses the system default
	MinSDK      int
	// Release builds a release package: not debuggable, without test hooks
	// or the trace switch, signed with Keystore and KeyAlias. A debug
	// package (Release false) is debuggable and signed with the Android
	// debug key (~/.android/debug.keystore, created by keytool if missing,
	// as the Android tools do); it is for testing, never for a store.
	Release bool
	// Bundle builds an Android App Bundle (.aab, for Google Play) instead of
	// an APK; it needs Release and bundletool.
	Bundle bool
	// Keystore and KeyAlias name the release key. Its passwords are never
	// passed as arguments: the signing tools read them from the environment
	// variables named by KeystorePasswordEnv and KeyPasswordEnv (the key
	// password defaults to the keystore's).
	Keystore, KeyAlias                  string
	KeystorePasswordEnv, KeyPasswordEnv string
	// TestHooks adds the input method test receiver to the activity (see
	// imeTestHook). Only Android device tests build with it, never a
	// release.
	TestHooks bool
}

// Environment variables holding the release key's passwords.
const (
	KeystorePasswordVariable = "AHDCODE_ANDROID_KEYSTORE_PASSWORD"
	KeyPasswordVariable      = "AHDCODE_ANDROID_KEY_PASSWORD"
)

// CheckSigning refuses a release without a usable release key, and test
// hooks in a release.
func CheckSigning(app AndroidApp) error {
	if app.Bundle && !app.Release {
		return errors.New("an App Bundle (--format aab) is for Google Play and needs --release with your upload key")
	}
	if !app.Release {
		return nil
	}
	if app.TestHooks {
		return errors.New("test hooks cannot be built into a release")
	}
	if app.Keystore == "" || app.KeyAlias == "" {
		return errors.New("--release needs --keystore <file> and --key-alias <alias>; the keystore password is read from " + KeystorePasswordVariable)
	}
	info, err := os.Stat(app.Keystore)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("the keystore %s is not a readable file", app.Keystore)
	}
	if filepath.Base(app.Keystore) == "debug.keystore" || app.KeyAlias == "androiddebugkey" {
		return errors.New("a release cannot be signed with the Android debug key")
	}
	if app.KeystorePasswordEnv == "" || os.Getenv(app.KeystorePasswordEnv) == "" {
		return errors.New("set " + KeystorePasswordVariable + " to the keystore's password; it is never taken as an argument")
	}
	return nil
}

// The oldest Android version AhdCode applications run on (Android 6.0).
const DefaultMinSDK = 23

var (
	applicationIDPattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$`)
	javaKeywords         = map[string]bool{
		"abstract": true, "assert": true, "boolean": true, "break": true, "byte": true, "case": true, "catch": true,
		"char": true, "class": true, "const": true, "continue": true, "default": true, "do": true, "double": true,
		"else": true, "enum": true, "extends": true, "final": true, "finally": true, "float": true, "for": true,
		"goto": true, "if": true, "implements": true, "import": true, "instanceof": true, "int": true,
		"interface": true, "long": true, "native": true, "new": true, "package": true, "private": true,
		"protected": true, "public": true, "return": true, "short": true, "static": true, "strictfp": true,
		"super": true, "switch": true, "synchronized": true, "this": true, "throw": true, "throws": true,
		"transient": true, "try": true, "void": true, "volatile": true, "while": true, "true": true,
		"false": true, "null": true, "_": true,
	}
)

// ValidApplicationID reports whether id can be an application id and Java
// package: two or more dot-separated Java identifiers, no keywords.
func ValidApplicationID(id string) bool {
	if len(id) > 150 || !applicationIDPattern.MatchString(id) {
		return false
	}
	for _, part := range strings.Split(id, ".") {
		if javaKeywords[part] {
			return false
		}
	}
	return true
}

// DefaultApplicationID derives an id from an application name, such as
// "Ledger App" → dev.ahdcode.app.ledger_app.
func DefaultApplicationID(name string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			builder.WriteRune(r)
		case builder.Len() > 0 && !strings.HasSuffix(builder.String(), "_"):
			builder.WriteByte('_')
		}
	}
	last := strings.Trim(builder.String(), "_")
	if last == "" || last[0] >= '0' && last[0] <= '9' || javaKeywords[last] {
		last = "app_" + last
	}
	return "dev.ahdcode.app." + strings.TrimSuffix(last, "_")
}

// Runner runs a tool and returns its combined output; tests replace it.
type Runner func(dir string, env []string, name string, args ...string) (string, error)

// ExecRunner runs real programs.
func ExecRunner(dir string, env []string, name string, args ...string) (string, error) {
	command := exec.Command(name, args...)
	command.Dir = dir
	command.Env = append(os.Environ(), env...)
	output, err := command.CombinedOutput()
	return string(output), err
}

// Binder produces the AAR for a prepared workspace: it runs the binding
// tool there. The build package provides it, so this package needs no
// knowledge of how the workspace was made.
type Binder func(goTargets []string, minSDK int, javaPackage, aarPath string, env []string) (string, error)

// BuildAPK binds the workspace's entry package into an AAR and assembles,
// aligns and signs an APK (or, with app.Bundle, an App Bundle) at output.
// work is an empty private folder.
func BuildAPK(tools AndroidToolchain, app AndroidApp, bind Binder, run Runner, work, output string) error {
	if err := CheckSigning(app); err != nil {
		return err
	}
	if app.Bundle && tools.Bundletool == "" {
		return errors.New("an App Bundle needs Google's bundletool: download bundletool-all-<version>.jar from https://github.com/google/bundletool/releases and set AHDCODE_BUNDLETOOL to its path")
	}
	if !ValidApplicationID(app.ID) {
		return fmt.Errorf("%q cannot be an Android application id; use two or more dot-separated names such as dev.ahdcode.app.notes", app.ID)
	}
	if len(app.Targets) == 0 {
		return errors.New("no Android target was given")
	}
	var goTargets, abis []string
	for _, target := range app.Targets {
		known, ok := AndroidTargets[target]
		if !ok {
			return fmt.Errorf("unknown Android target %q", target)
		}
		goTargets = append(goTargets, known.GoTarget)
		abis = append(abis, known.ABI)
	}
	if app.MinSDK == 0 {
		app.MinSDK = DefaultMinSDK
	}
	if app.VersionCode <= 0 {
		app.VersionCode = 1
	}
	if app.VersionName == "" {
		app.VersionName = "1.0"
	}
	env := []string{"ANDROID_HOME=" + tools.SDK, "ANDROID_NDK_HOME=" + tools.NDK}

	// 1. The program and the Java glue, as an AAR.
	aar := filepath.Join(work, "app.aar")
	if output, err := bind(goTargets, app.MinSDK, app.ID, aar, env); err != nil {
		return fmt.Errorf("binding the program for Android failed:\n%s", strings.TrimSpace(output))
	}
	classesJar, libraries, err := readAAR(aar, abis)
	if err != nil {
		return err
	}

	// 2. Resources and manifest.
	resources := filepath.Join(work, "res")
	compiled := filepath.Join(work, "compiled")
	for _, dir := range []string{resources, compiled} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	manifest := filepath.Join(work, "AndroidManifest.xml")
	if err := os.WriteFile(manifest, []byte(androidManifest(app, len(app.Icon) > 0)), 0o600); err != nil {
		return err
	}
	link := []string{"link", "--manifest", manifest, "-I", tools.PlatformJar,
		"--min-sdk-version", strconv.Itoa(app.MinSDK), "--target-sdk-version", strconv.Itoa(tools.Platform)}
	if len(app.Icon) > 0 {
		iconDir := filepath.Join(resources, "mipmap")
		if err := os.MkdirAll(iconDir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(iconDir, "ic_launcher.png"), app.Icon, 0o600); err != nil {
			return err
		}
		if output, err := run(work, nil, tools.buildTool("aapt2"), "compile", "--dir", resources, "-o", filepath.Join(compiled, "res.zip")); err != nil {
			return fmt.Errorf("aapt2 could not compile the icon:\n%s", strings.TrimSpace(output))
		}
		link = append(link, filepath.Join(compiled, "res.zip"))
	}
	linked := append(append([]string(nil), link...), "-o", filepath.Join(work, "base.apk"))
	if app.Bundle {
		// An App Bundle holds the manifest and resources in protocol
		// buffer form, which Google Play turns into APKs.
		linked = append(append([]string(nil), link...), "--proto-format", "-o", filepath.Join(work, "base-proto.zip"))
	}
	if output, err := run(work, nil, tools.buildTool("aapt2"), linked...); err != nil {
		return fmt.Errorf("aapt2 could not link the manifest:\n%s", strings.TrimSpace(output))
	}

	// 3. The activity, compiled and converted with the binding's classes.
	sourceFile := filepath.Join(work, "src", filepath.FromSlash(strings.ReplaceAll(app.ID, ".", "/")), "MainActivity.java")
	if err := os.MkdirAll(filepath.Dir(sourceFile), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(sourceFile, []byte(mainActivity(app.ID, app.TestHooks, app.Release)), 0o600); err != nil {
		return err
	}
	jarPath := filepath.Join(work, "classes.jar")
	if err := os.WriteFile(jarPath, classesJar, 0o600); err != nil {
		return err
	}
	classes := filepath.Join(work, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		return err
	}
	if output, err := run(work, nil, tools.Javac, "--release", "11", "-nowarn", "-encoding", "UTF-8",
		"-cp", tools.PlatformJar+string(os.PathListSeparator)+jarPath, "-d", classes, sourceFile); err != nil {
		return fmt.Errorf("javac could not compile the activity:\n%s", strings.TrimSpace(output))
	}
	classFiles, err := filesUnder(classes, ".class")
	if err != nil {
		return err
	}
	dex := filepath.Join(work, "dex")
	if err := os.MkdirAll(dex, 0o755); err != nil {
		return err
	}
	d8 := append([]string{"--release", "--min-api", strconv.Itoa(app.MinSDK), "--lib", tools.PlatformJar, "--output", dex}, classFiles...)
	if output, err := run(work, nil, tools.buildTool("d8"), append(d8, jarPath)...); err != nil {
		return fmt.Errorf("d8 could not convert the classes:\n%s", strings.TrimSpace(output))
	}
	dexBytes, err := os.ReadFile(filepath.Join(dex, "classes.dex"))
	if err != nil {
		return err
	}

	if app.Bundle {
		return buildBundle(tools, app, run, work, dexBytes, libraries, output)
	}

	// 4. The APK: aapt2's output plus code and native libraries, aligned
	// (native libraries on 16 KiB pages, as Android 15 requires) and signed.
	unaligned := filepath.Join(work, "unaligned.apk")
	if err := assembleAPK(filepath.Join(work, "base.apk"), unaligned, dexBytes, libraries); err != nil {
		return err
	}
	aligned := filepath.Join(work, "aligned.apk")
	if output, err := run(work, nil, tools.buildTool("zipalign"), "-f", "-P", "16", "4", unaligned, aligned); err != nil {
		return fmt.Errorf("zipalign failed:\n%s", strings.TrimSpace(output))
	}
	key, err := signingKey(tools, app, run)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return err
	}
	sign := append(append([]string{"sign"}, key.apksigner()...),
		"--min-sdk-version", strconv.Itoa(app.MinSDK), "--out", output, aligned)
	if text, err := run(work, nil, tools.buildTool("apksigner"), sign...); err != nil {
		return fmt.Errorf("apksigner failed:\n%s", strings.TrimSpace(text))
	}
	certificates, err := run(work, nil, tools.buildTool("apksigner"), "verify", "--print-certs", output)
	if err != nil {
		return fmt.Errorf("the signed APK does not verify:\n%s", strings.TrimSpace(certificates))
	}
	if app.Release && strings.Contains(certificates, "CN=Android Debug") {
		os.Remove(output)
		return errors.New("the release APK was signed with an Android debug certificate; use your release key")
	}
	return nil
}

// signing is the key an APK or App Bundle is signed with. Passwords of a
// release key stay in the environment variables the user set; the tools
// read them there, so they never appear in a command line.
type signing struct {
	keystore, alias    string
	storeEnv, keyEnv   string // release: variable names
	storePass, keyPass string // debug: the Android debug key's well-known passwords
}

func (key signing) apksigner() []string {
	arguments := []string{"--ks", key.keystore, "--ks-key-alias", key.alias}
	if key.storeEnv != "" {
		return append(arguments, "--ks-pass", "env:"+key.storeEnv, "--key-pass", "env:"+key.keyEnv)
	}
	return append(arguments, "--ks-pass", "pass:"+key.storePass, "--key-pass", "pass:"+key.keyPass)
}

// buildBundle writes a signed App Bundle: a base module (manifest and
// resources in protocol buffer form, code, native libraries) that
// bundletool turns into a bundle, with native libraries stored
// uncompressed on 16 KiB pages in the APKs Google Play makes from it.
func buildBundle(tools AndroidToolchain, app AndroidApp, run Runner, work string, dex []byte, libraries map[string][]byte, output string) error {
	module := filepath.Join(work, "base-module.zip")
	if err := assembleModule(filepath.Join(work, "base-proto.zip"), module, dex, libraries); err != nil {
		return err
	}
	config := filepath.Join(work, "BundleConfig.json")
	if err := os.WriteFile(config, []byte(bundleConfig), 0o600); err != nil {
		return err
	}
	unsigned := filepath.Join(work, "unsigned.aab")
	if text, err := run(work, nil, tools.Java, "-jar", tools.Bundletool, "build-bundle",
		"--modules="+module, "--config="+config, "--output="+unsigned); err != nil {
		return fmt.Errorf("bundletool could not build the App Bundle:\n%s", strings.TrimSpace(text))
	}
	key, err := signingKey(tools, app, run)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return err
	}
	if text, err := run(work, nil, tools.Jarsigner, "-keystore", key.keystore,
		"-storepass:env", key.storeEnv, "-keypass:env", key.keyEnv,
		"-signedjar", output, unsigned, key.alias); err != nil {
		return fmt.Errorf("jarsigner could not sign the App Bundle:\n%s", strings.TrimSpace(text))
	}
	verified, err := run(work, nil, tools.Jarsigner, "-verify", "-certs", output)
	if err != nil || !strings.Contains(verified, "jar verified") {
		os.Remove(output)
		return fmt.Errorf("the signed App Bundle does not verify:\n%s", strings.TrimSpace(verified))
	}
	if strings.Contains(verified, "CN=Android Debug") {
		os.Remove(output)
		return errors.New("the App Bundle was signed with an Android debug certificate; use your upload key")
	}
	if text, err := run(work, nil, tools.Java, "-jar", tools.Bundletool, "validate", "--bundle="+output); err != nil {
		os.Remove(output)
		return fmt.Errorf("bundletool does not accept the App Bundle:\n%s", strings.TrimSpace(text))
	}
	return nil
}

// bundleConfig keeps native libraries uncompressed and aligned to 16 KiB
// pages in the APKs generated from the bundle, as in AhdCode's APKs.
const bundleConfig = `{"optimizations": {"uncompressNativeLibraries": {"enabled": true, "alignment": "PAGE_ALIGNMENT_16K"}}}
`

// assembleModule rearranges aapt2's protocol buffer output into a bundle
// module: manifest/AndroidManifest.xml, resources.pb, res/, dex/ and lib/.
func assembleModule(proto, output string, dex []byte, libraries map[string][]byte) error {
	reader, err := zip.OpenReader(proto)
	if err != nil {
		return fmt.Errorf("aapt2's output cannot be read: %v", err)
	}
	defer reader.Close()
	file, err := os.Create(output)
	if err != nil {
		return err
	}
	writer := zip.NewWriter(file)
	stamp := time.Date(1981, 1, 1, 0, 0, 0, 0, time.UTC)
	write := func(name string, data []byte) error {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: stamp})
		if err != nil {
			return err
		}
		_, err = entry.Write(data)
		return err
	}
	for _, entry := range reader.File {
		name := entry.Name
		switch {
		case name == "AndroidManifest.xml":
			name = "manifest/AndroidManifest.xml"
		case name == "resources.pb" || strings.HasPrefix(name, "res/"):
		default:
			continue
		}
		source, err := entry.Open()
		if err != nil {
			writer.Close()
			file.Close()
			return err
		}
		data, err := io.ReadAll(source)
		source.Close()
		if err == nil {
			err = write(name, data)
		}
		if err != nil {
			writer.Close()
			file.Close()
			return err
		}
	}
	names := []string{}
	for name := range libraries {
		names = append(names, name)
	}
	sort.Strings(names)
	if err := write("dex/classes.dex", dex); err != nil {
		writer.Close()
		file.Close()
		return err
	}
	for _, name := range names {
		if err := write(name, libraries[name]); err != nil {
			writer.Close()
			file.Close()
			return err
		}
	}
	if err := writer.Close(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// readAAR returns the AAR's classes.jar and its native libraries for abis,
// as APK entry names.
func readAAR(path string, abis []string) ([]byte, map[string][]byte, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, nil, fmt.Errorf("the binding tool wrote no usable AAR: %v", err)
	}
	defer reader.Close()
	var classes []byte
	libraries := map[string][]byte{}
	for _, file := range reader.File {
		var name string
		switch {
		case file.Name == "classes.jar":
		case strings.HasPrefix(file.Name, "jni/") && strings.HasSuffix(file.Name, ".so"):
			name = "lib/" + strings.TrimPrefix(file.Name, "jni/")
		default:
			continue
		}
		stream, err := file.Open()
		if err != nil {
			return nil, nil, err
		}
		data, err := io.ReadAll(io.LimitReader(stream, 512<<20))
		stream.Close()
		if err != nil {
			return nil, nil, err
		}
		if name == "" {
			classes = data
		} else {
			libraries[name] = data
		}
	}
	if classes == nil {
		return nil, nil, errors.New("the AAR has no classes.jar")
	}
	for _, abi := range abis {
		if _, ok := libraries["lib/"+abi+"/libgojni.so"]; !ok {
			return nil, nil, fmt.Errorf("the AAR has no native library for %s", abi)
		}
	}
	return classes, libraries, nil
}

// assembleAPK copies aapt2's APK and adds classes.dex (compressed) and the
// native libraries (stored, so the platform maps them from the APK).
func assembleAPK(base, output string, dex []byte, libraries map[string][]byte) error {
	reader, err := zip.OpenReader(base)
	if err != nil {
		return err
	}
	defer reader.Close()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, file := range reader.File {
		if err := writer.Copy(file); err != nil {
			return err
		}
	}
	add := func(name string, method uint16, data []byte) error {
		header := &zip.FileHeader{Name: name, Method: method}
		header.Modified = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
		stream, err := writer.CreateHeader(header)
		if err != nil {
			return err
		}
		_, err = stream.Write(data)
		return err
	}
	if err := add("classes.dex", zip.Deflate, dex); err != nil {
		return err
	}
	names := make([]string, 0, len(libraries))
	for name := range libraries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := add(name, zip.Store, libraries[name]); err != nil {
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return os.WriteFile(output, buffer.Bytes(), 0o600)
}

// signingKey returns the keystore to sign with, creating the standard
// Android debug key when none was given and none exists yet.
func signingKey(tools AndroidToolchain, app AndroidApp, run Runner) (signing, error) {
	if app.Release {
		keyEnv := app.KeyPasswordEnv
		if keyEnv == "" || os.Getenv(keyEnv) == "" {
			keyEnv = app.KeystorePasswordEnv
		}
		return signing{keystore: app.Keystore, alias: app.KeyAlias, storeEnv: app.KeystorePasswordEnv, keyEnv: keyEnv}, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return signing{}, fmt.Errorf("no home folder for the Android debug key: %v", err)
	}
	keystore := filepath.Join(home, ".android", "debug.keystore")
	if !isFile(keystore) {
		if err := os.MkdirAll(filepath.Dir(keystore), 0o700); err != nil {
			return signing{}, err
		}
		if output, err := run("", nil, tools.Keytool, "-genkeypair", "-keystore", keystore, "-storepass", "android",
			"-keypass", "android", "-alias", "androiddebugkey", "-keyalg", "RSA", "-keysize", "2048",
			"-validity", "10000", "-dname", "CN=Android Debug,O=Android,C=US"); err != nil {
			return signing{}, fmt.Errorf("keytool could not create the Android debug key:\n%s", strings.TrimSpace(output))
		}
	}
	return signing{keystore: keystore, alias: "androiddebugkey", storePass: "android", keyPass: "android"}, nil
}

func filesUnder(root, suffix string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(path, suffix) {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

func xmlAttribute(text string) string {
	var builder strings.Builder
	for _, r := range text {
		switch r {
		case '&':
			builder.WriteString("&amp;")
		case '<':
			builder.WriteString("&lt;")
		case '>':
			builder.WriteString("&gt;")
		case '"':
			builder.WriteString("&quot;")
		case '\'':
			builder.WriteString("&apos;")
		default:
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

// androidManifest declares one full-screen activity. The application asks
// for no permissions; it keeps its data in its own private storage.
func androidManifest(app AndroidApp, icon bool) string {
	iconAttribute := ""
	if icon {
		iconAttribute = ` android:icon="@mipmap/ic_launcher"`
	}
	return `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android"
    package="` + app.ID + `"
    android:versionCode="` + strconv.Itoa(app.VersionCode) + `"
    android:versionName="` + xmlAttribute(app.VersionName) + `">
  <application android:label="` + xmlAttribute(app.Label) + `"` + iconAttribute + `
      android:hasCode="true" android:allowBackup="false" android:extractNativeLibs="false"
      android:debuggable="` + strconv.FormatBool(!app.Release) + `">
    <activity android:name=".MainActivity" android:exported="true"
        android:configChanges="orientation|screenSize|screenLayout|keyboardHidden|keyboard|navigation|uiMode|density"
        android:windowSoftInputMode="adjustResize">
      <intent-filter>
        <action android:name="android.intent.action.MAIN"/>
        <category android:name="android.intent.category.LAUNCHER"/>
      </intent-filter>
    </activity>
  </application>
</manifest>
`
}

// mainActivity shows the program's screens and forwards the platform's
// lifecycle and back gesture to it. Configuration changes (rotation, a
// keyboard) do not restart the activity: the program keeps running and its
// screen is laid out again. The view is kept inside the safe area: the
// system bars, a display cutout and the on-screen keyboard are applied as
// padding, so the program never draws or receives taps under them (Android
// 15 draws every application edge to edge).
func mainActivity(id string, testHooks, release bool) string {
	hook, call := "", ""
	if testHooks && !release {
		hook, call = imeTestHook(id), "\n        startInputMethodTestHook();"
	}
	// A debug build logs the window loop's trace when a test starts it with
	// ahdcode_trace; a release build has no such switch.
	trace := `
        // A test starts the activity with ahdcode_trace to log the window
        // loop's transitions (screens shown and closed, Back, touches).
        if (getIntent() != null && getIntent().getBooleanExtra("ahdcode_trace", false)) {
            Ahdmobile.trace(true);
            ScreenView.trace = true;
            startStallWatch();
        }`
	// diagnostics measure, in a traced debug build, each stage a touch goes
	// through before it reaches the program: the activity (and how late it
	// arrives there), the main thread (stalls), window focus and keyboard
	// insets. A release build has none of it.
	diagnostics := `
    // Every touch the window delivers to the activity, how long after the
    // event it arrives, and whether a view took it.
    @Override
    public boolean dispatchTouchEvent(MotionEvent event) {
        boolean traced = ScreenView.trace && event.getActionMasked() != MotionEvent.ACTION_MOVE;
        if (traced) {
            android.util.Log.d("AhdCode", "activity touch " + event.getActionMasked() + " touch mode "
                + getWindow().getDecorView().isInTouchMode() + " at " + event.getX() + ","
                + event.getY() + " t=" + event.getEventTime() + " late "
                + (android.os.SystemClock.uptimeMillis() - event.getEventTime()) + " ms");
        }
        boolean handled = super.dispatchTouchEvent(event);
        if (traced) {
            android.util.Log.d("AhdCode", "activity touch " + event.getActionMasked() + " handled " + handled
                + " focus " + (getCurrentFocus() == null ? "none" : getCurrentFocus().getClass().getSimpleName()));
        }
        return handled;
    }

    // Every key the window delivers to the activity, and which view has the
    // focus then (the screen or the text field).
    @Override
    public boolean dispatchKeyEvent(KeyEvent event) {
        if (ScreenView.trace && event.getAction() == KeyEvent.ACTION_DOWN) {
            android.util.Log.d("AhdCode", "activity key " + KeyEvent.keyCodeToString(event.getKeyCode())
                + " touch mode " + getWindow().getDecorView().isInTouchMode() + " focus "
                + (getCurrentFocus() == null ? "none" : getCurrentFocus().getClass().getSimpleName())
                + " late " + (android.os.SystemClock.uptimeMillis() - event.getEventTime()) + " ms");
        }
        return super.dispatchKeyEvent(event);
    }

    // The main thread posts to itself every 100 ms; a longer gap is a stall
    // during which no touch can be delivered.
    private void startStallWatch() {
        final Handler handler = new Handler(Looper.getMainLooper());
        handler.post(new Runnable() {
            private long last = android.os.SystemClock.uptimeMillis();

            @Override
            public void run() {
                long now = android.os.SystemClock.uptimeMillis();
                if (now - last > 400) {
                    android.util.Log.d("AhdCode", "main thread stalled " + (now - last - 100) + " ms until " + now);
                }
                last = now;
                handler.postDelayed(this, 100);
            }
        });
    }

    private static void traceLine(String text) {
        if (ScreenView.trace) {
            android.util.Log.d("AhdCode", text);
        }
    }
`
	focusTrace := `
        traceLine("window focus " + focused + " touch mode " + view.isInTouchMode() + " t=" + android.os.SystemClock.uptimeMillis());`
	insetsTrace := `
                    traceLine("insets ime " + insets.getInsets(WindowInsets.Type.ime()).bottom + " visible "
                        + insets.isVisible(WindowInsets.Type.ime()) + " t=" + android.os.SystemClock.uptimeMillis());`
	touchTrace := `                if (trace && kind != 1) {
                    android.util.Log.d("AhdCode", "touch " + kind + " id " + id + " at "
                        + event.getX(i) + "," + event.getY(i) + " t=" + event.getEventTime());
                }
`
	if release {
		trace, diagnostics, focusTrace, insetsTrace, touchTrace = "", "", "", "", ""
	}
	return `package ` + id + `;

import android.app.Activity;
import android.content.Context;
import android.graphics.Insets;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.Editable;
import android.text.InputType;
import android.text.Selection;
import android.text.TextWatcher;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowInsets;
import android.view.inputmethod.BaseInputConnection;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputConnection;
import android.view.inputmethod.InputConnectionWrapper;
import android.view.inputmethod.InputMethodManager;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.TextView;
import ` + id + `.ahdmobile.Ahdmobile;
import ` + id + `.ahdmobile.EbitenView;
import ` + id + `.ahdmobile.TextInput;

public class MainActivity extends Activity {
    private EbitenView view;
    private Field field;

    // Field is the platform text field of the focused GUI text field. While a
    // GUI field has the focus, this transparent EditText holds its text and
    // is the one copy the on-screen keyboard edits: typing, deleting,
    // corrections and composing all happen here, as in any Android text
    // field. After every change it reports the whole field (text, selection,
    // composing region) to the program, which shows it; the program gives it
    // text only when a field takes the focus or the program itself changes
    // the text. Every report carries the generation of the program's latest
    // request, so the program can tell reports made before that request from
    // those made after it.
    static final class Field extends EditText implements TextInput {
        private final Handler main = new Handler(Looper.getMainLooper());
        private final View screen;
        private long generation; // 0 while no GUI field is being edited
        private boolean seeding;
        private boolean reportPosted;
        private boolean hidePending;
        private String lastText;
        private long lastGeneration = -1;
        private int lastAnchor = -1, lastCaret = -1, lastStart = -1, lastEnd = -1;

        Field(Context context, View screen) {
            super(context);
            this.screen = screen;
            setAlpha(0f);
            setBackground(null);
            setFocusableInTouchMode(true);
            if (Build.VERSION.SDK_INT >= 26) {
                setDefaultFocusHighlightEnabled(false);
            }
            setImeOptions(EditorInfo.IME_ACTION_DONE | EditorInfo.IME_FLAG_NO_EXTRACT_UI | EditorInfo.IME_FLAG_NO_FULLSCREEN);
            if (Build.VERSION.SDK_INT >= 26) {
                setImportantForAutofill(IMPORTANT_FOR_AUTOFILL_NO);
            }
            addTextChangedListener(new TextWatcher() {
                @Override public void beforeTextChanged(CharSequence s, int start, int count, int after) {}
                @Override public void onTextChanged(CharSequence s, int start, int before, int count) {}
                @Override public void afterTextChanged(Editable s) { scheduleReport(); }
            });
            setOnEditorActionListener(new TextView.OnEditorActionListener() {
                @Override
                public boolean onEditorAction(TextView v, int action, KeyEvent event) {
                    if (generation != 0 && (event == null || event.getAction() == KeyEvent.ACTION_DOWN)) {
                        report();
                        Ahdmobile.textAction(generation, "enter");
                    }
                    return true;
                }
            });
        }

        // A report waits until the operation that changed the field is
        // complete (an input method edit changes the text, then its
        // composing region), so every report is a whole, settled state.
        private void scheduleReport() {
            if (seeding || reportPosted) {
                return;
            }
            reportPosted = true;
            main.post(new Runnable() {
                @Override public void run() { reportPosted = false; report(); }
            });
        }

        private void report() {
            if (generation == 0) {
                return;
            }
            Editable e = getText();
            String text = e.toString();
            int length = text.length();
            int anchor = Math.min(Math.max(Selection.getSelectionStart(e), 0), length);
            int caret = Math.min(Math.max(Selection.getSelectionEnd(e), 0), length);
            int start = BaseInputConnection.getComposingSpanStart(e);
            int end = BaseInputConnection.getComposingSpanEnd(e);
            if (start < 0 || end < 0) {
                start = 0;
                end = 0;
            } else if (start > end) {
                int swap = start; start = end; end = swap;
            }
            if (generation == lastGeneration && text.equals(lastText) && anchor == lastAnchor && caret == lastCaret
                && start == lastStart && end == lastEnd) {
                return;
            }
            lastGeneration = generation; lastText = text; lastAnchor = anchor; lastCaret = caret;
            lastStart = start; lastEnd = end;
            Ahdmobile.textState(generation, text, anchor, caret, start, end);
        }

        @Override
        protected void onSelectionChanged(int selStart, int selEnd) {
            super.onSelectionChanged(selStart, selEnd);
            if (main != null) {
                scheduleReport();
            }
        }

        // Some input method operations change only the composing region;
        // report after them too.
        @Override
        public InputConnection onCreateInputConnection(EditorInfo outAttrs) {
            InputConnection connection = super.onCreateInputConnection(outAttrs);
            if (connection == null) {
                return null;
            }
            return new InputConnectionWrapper(connection, false) {
                @Override public boolean finishComposingText() { boolean done = super.finishComposingText(); scheduleReport(); return done; }
                @Override public boolean setComposingRegion(int start, int end) { boolean done = super.setComposingRegion(start, end); scheduleReport(); return done; }
                @Override public boolean setComposingText(CharSequence text, int position) { boolean done = super.setComposingText(text, position); scheduleReport(); return done; }
                @Override public boolean commitText(CharSequence text, int position) { boolean done = super.commitText(text, position); scheduleReport(); return done; }
                @Override public boolean deleteSurroundingText(int before, int after) { boolean done = super.deleteSurroundingText(before, after); scheduleReport(); return done; }
                @Override public boolean endBatchEdit() { boolean done = super.endBatchEdit(); scheduleReport(); return done; }
            };
        }

        // Taps belong to the program's screen, under this field.
        @Override
        public boolean onTouchEvent(MotionEvent event) {
            return false;
        }

        @Override
        public boolean onKeyDown(int keyCode, KeyEvent event) {
            if (keyCode == KeyEvent.KEYCODE_TAB && generation != 0) {
                report();
                Ahdmobile.textAction(generation, event.isShiftPressed() ? "backtab" : "tab");
                return true;
            }
            return super.onKeyDown(keyCode, event);
        }

        // Back while the keyboard is shown is the user closing it: the GUI
        // field gives up the focus; the screen stays.
        @Override
        public boolean onKeyPreIme(int keyCode, KeyEvent event) {
            if (keyCode == KeyEvent.KEYCODE_BACK && event.getAction() == KeyEvent.ACTION_UP && generation != 0 && keyboardShown()) {
                long ended = generation;
                BaseInputConnection.removeComposingSpans(getText());
                report();
                generation = 0;
                Ahdmobile.textAction(ended, "ended");
                release();
                return true;
            }
            return super.onKeyPreIme(keyCode, event);
        }

        private boolean keyboardShown() {
            if (Build.VERSION.SDK_INT >= 30) {
                WindowInsets insets = getRootWindowInsets();
                return insets != null && insets.isVisible(WindowInsets.Type.ime());
            }
            return true;
        }

        private InputMethodManager keyboard() {
            return (InputMethodManager) getContext().getSystemService(Context.INPUT_METHOD_SERVICE);
        }

        void showKeyboard() {
            if (generation != 0 && hasWindowFocus()) {
                keyboard().showSoftInput(this, 0);
            }
        }

        // release hides the keyboard and gives the key focus back to the
        // program's screen.
        private void release() {
            keyboard().hideSoftInputFromWindow(getWindowToken(), 0);
            clearFocus();
            screen.requestFocus();
        }

        private static int kindType(String kind) {
            switch (kind) {
                case "password":
                    return InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD;
                case "area":
                    return InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_MULTI_LINE;
                default:
                    return InputType.TYPE_CLASS_TEXT;
            }
        }

        private static int clamp(long index, int length) {
            return (int) Math.min(Math.max(index, 0), length);
        }

        // The TextInput methods are called by the program on its own thread;
        // they act on this thread, in call order.
        @Override
        public void start(final long next, final String text, final long anchor, final long caret, final String kind) {
            main.post(new Runnable() {
                @Override
                public void run() {
                    generation = next;
                    hidePending = false;
                    seeding = true;
                    int type = kindType(kind);
                    if (getInputType() != type) {
                        setInputType(type);
                    }
                    setText(text);
                    Selection.setSelection(getText(), clamp(anchor, text.length()), clamp(caret, text.length()));
                    seeding = false;
                    if (!hasFocus()) {
                        requestFocus();
                    }
                    showKeyboard();
                    report();
                }
            });
        }

        @Override
        public void select(final long next, final long anchor, final long caret) {
            main.post(new Runnable() {
                @Override
                public void run() {
                    if (generation == 0) {
                        return;
                    }
                    generation = next;
                    int length = getText().length();
                    Selection.setSelection(getText(), clamp(anchor, length), clamp(caret, length));
                    showKeyboard();
                    report();
                }
            });
        }

        @Override
        public void stop(final long stopped) {
            main.post(new Runnable() {
                @Override
                public void run() {
                    if (generation != stopped) {
                        return;
                    }
                    // What was being composed is kept, as committed text.
                    BaseInputConnection.removeComposingSpans(getText());
                    report();
                    generation = 0;
                    Ahdmobile.textAction(stopped, "stopped");
                    // The keyboard stays when the program gives the field
                    // new text at once (the focus moved to another field).
                    hidePending = true;
                    main.post(new Runnable() {
                        @Override
                        public void run() {
                            if (hidePending && generation == 0) {
                                hidePending = false;
                                release();
                            }
                        }
                    });
                }
            });
        }
    }

    // ScreenView reports every touch event to the program's window loop, in
    // order, before Ebitengine sees it. The loop takes them as a queue, so no
    // tap is lost however short it is or however slowly frames are drawn,
    // and a long press lasts exactly as long as the finger stays down.
    static final class ScreenView extends EbitenView {
        static boolean trace;

        ScreenView(Context context) {
            super(context);
            // The screen fills the application: Android's default focus
            // highlight, drawn over a focused view while the window is not
            // in touch mode (after a key, Back, a hardware keyboard), would
            // darken all of it by 12% (D13). The program draws its own
            // focus.
            if (Build.VERSION.SDK_INT >= 26) {
                setDefaultFocusHighlightEnabled(false);
            }
        }

        @Override
        public boolean onTouchEvent(MotionEvent event) {
            int action = event.getActionMasked();
            int index = event.getActionIndex();
            float density = getResources().getDisplayMetrics().density;
            for (int i = 0; i < event.getPointerCount(); i++) {
                int kind;
                if (action == MotionEvent.ACTION_CANCEL) {
                    kind = 3;
                } else if (i != index) {
                    kind = 1;
                } else if (action == MotionEvent.ACTION_DOWN || action == MotionEvent.ACTION_POINTER_DOWN) {
                    kind = 0;
                } else if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_POINTER_UP) {
                    kind = 2;
                } else {
                    kind = 1;
                }
                int id = event.getPointerId(i);
` + touchTrace + `                Ahdmobile.touch(kind, id, event.getX(i) / density, event.getY(i) / density);
            }
            return super.onTouchEvent(event);
        }

        // A key that arrives before the program has handled the touches
        // already reported is held, then delivered in order to the view
        // that has the focus once it has (D12): a tap on a TextInput gives
        // the focus to the text field only when the program takes the tap,
        // and a key typed in between would otherwise reach the screen,
        // which does not type into a field being edited. System keys (Back,
        // Home, volume) are never held. A key is held at most 500 ms.
        private final java.util.ArrayList<KeyEvent> held = new java.util.ArrayList<KeyEvent>();
        private final Handler keys = new Handler(Looper.getMainLooper());
        private long heldSince;
        private boolean checking, delivering;

        @Override
        public boolean dispatchKeyEvent(KeyEvent event) {
            if (!delivering && !event.isSystem() && (!held.isEmpty() || !Ahdmobile.inputSettled())) {
                if (held.isEmpty()) {
                    heldSince = android.os.SystemClock.uptimeMillis();
                }
                held.add(new KeyEvent(event));
                check();
                return true;
            }
            return super.dispatchKeyEvent(event);
        }

        private void check() {
            if (checking) {
                return;
            }
            checking = true;
            keys.postDelayed(new Runnable() {
                @Override
                public void run() {
                    checking = false;
                    if (held.isEmpty()) {
                        return;
                    }
                    if (!Ahdmobile.inputSettled() && android.os.SystemClock.uptimeMillis() - heldSince < 500) {
                        check();
                        return;
                    }
                    // After what the program queued on this thread while it
                    // handled the touches (giving the text field the focus).
                    keys.post(new Runnable() {
                        @Override
                        public void run() {
                            deliver();
                        }
                    });
                }
            }, 8);
        }

        private void deliver() {
            java.util.ArrayList<KeyEvent> events = new java.util.ArrayList<KeyEvent>(held);
            held.clear();
            View focus = ((Activity) getContext()).getCurrentFocus();
            delivering = true;
            try {
                for (KeyEvent event : events) {
                    if (focus == null || focus == this) {
                        dispatchKeyEvent(event);
                    } else {
                        focus.dispatchKeyEvent(event);
                    }
                }
            } finally {
                delivering = false;
            }
        }

        // The Back key belongs to the activity, which reports it to the
        // program as the back gesture; the view must not consume it.
        @Override
        public boolean onKeyDown(int keyCode, android.view.KeyEvent event) {
            if (keyCode == android.view.KeyEvent.KEYCODE_BACK) {
                return false;
            }
            return super.onKeyDown(keyCode, event);
        }

        @Override
        public boolean onKeyUp(int keyCode, android.view.KeyEvent event) {
            if (keyCode == android.view.KeyEvent.KEYCODE_BACK) {
                return false;
            }
            return super.onKeyUp(keyCode, event);
        }
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);` + trace + `
        Ahdmobile.start(getFilesDir().getAbsolutePath(), getCacheDir().getAbsolutePath());` + call + `
        view = new ScreenView(this);
        field = new Field(this, view);
        FrameLayout root = new FrameLayout(this);
        root.addView(view, new FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        root.addView(field, new FrameLayout.LayoutParams(1, 1));
        Ahdmobile.setTextInput(field);
        root.setOnApplyWindowInsetsListener(new View.OnApplyWindowInsetsListener() {
            @Override
            @SuppressWarnings("deprecation")
            public WindowInsets onApplyWindowInsets(View v, WindowInsets insets) {
                if (Build.VERSION.SDK_INT >= 30) {
                    Insets safe = insets.getInsets(WindowInsets.Type.systemBars()
                        | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
                    v.setPadding(safe.left, safe.top, safe.right, safe.bottom);` + insetsTrace + `
                } else {
                    v.setPadding(insets.getSystemWindowInsetLeft(), insets.getSystemWindowInsetTop(),
                        insets.getSystemWindowInsetRight(), insets.getSystemWindowInsetBottom());
                }
                return insets.consumeSystemWindowInsets();
            }
        });
        setContentView(root);
    }

    @Override
    protected void onPause() {
        super.onPause();
        Ahdmobile.onPause();
        view.suspendGame();
    }

    @Override
    protected void onResume() {
        super.onResume();
        view.resumeGame();
        Ahdmobile.onResume();
    }

    // The keyboard can be shown only while the window has the focus; show
    // it again when the focus comes back (from the background, a dialog).
    @Override
    public void onWindowFocusChanged(boolean focused) {
        super.onWindowFocusChanged(focused);` + focusTrace + `
        if (focused && field != null) {
            field.showKeyboard();
        }
    }

    @Override
    @SuppressWarnings("deprecation")
    public void onBackPressed() {
        Ahdmobile.back();
    }
` + diagnostics + hook + `}
`
}

// imeTestHook is test-only activity code: a broadcast receiver that acts as
// an input method on the focused view, through the same InputConnection a
// real keyboard uses (setComposingText, commitText, deleteSurroundingText,
// finishComposingText). adb cannot type Unicode or compose text, so device
// tests use it for Turkish letters, emoji and composition; the keyboard
// itself is opened by tapping and checked separately. The receiver accepts
// only senders holding android.permission.DUMP (adb's shell), and it is
// compiled only into APKs built for tests.
func imeTestHook(id string) string {
	return `
    private void startInputMethodTestHook() {
        android.content.BroadcastReceiver receiver = new android.content.BroadcastReceiver() {
            @Override
            public void onReceive(android.content.Context context, android.content.Intent intent) {
                View focused = getCurrentFocus();
                String op = intent.getStringExtra("op");
                String text = intent.getStringExtra("text");
                if (focused == null || op == null) {
                    android.util.Log.e("AhdCode", "ime test: nothing focused or no op");
                    return;
                }
                android.view.inputmethod.InputConnection connection =
                    focused.onCreateInputConnection(new android.view.inputmethod.EditorInfo());
                if (connection == null) {
                    android.util.Log.e("AhdCode", "ime test: the focused view takes no input");
                    return;
                }
                boolean done;
                switch (op) {
                    case "compose": done = connection.setComposingText(text, 1); break;
                    case "commit": done = connection.commitText(text, 1); break;
                    case "delete": done = connection.deleteSurroundingText(Integer.parseInt(text), 0); break;
                    case "finish": done = connection.finishComposingText(); break;
                    default: done = false;
                }
                android.util.Log.d("AhdCode", "ime test " + op + " " + done + " on " + focused.getClass().getSimpleName());
            }
        };
        android.content.IntentFilter filter = new android.content.IntentFilter("` + id + `.IME_TEST");
        if (Build.VERSION.SDK_INT >= 33) {
            registerReceiver(receiver, filter, "android.permission.DUMP", null, android.content.Context.RECEIVER_EXPORTED);
        } else {
            registerReceiver(receiver, filter, "android.permission.DUMP", null);
        }
    }
`
}
