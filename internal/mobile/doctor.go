// Package mobile holds AhdCode's mobile build support. Doctor inspects, and
// never changes, the tools an Android or iOS build needs.
package mobile

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Status is the outcome of one check.
type Status string

const (
	OK      Status = "ok"
	Missing Status = "missing"
	Info    Status = "info"
)

// Check is one line of the report.
type Check struct {
	Name   string
	Status Status
	Detail string
}

// Environment is what Doctor looks at, so tests can describe a machine.
type Environment struct {
	GOOS    string
	Getenv  func(string) string
	Home    string
	Command func(name string, args ...string) (string, error)
	GoTool  string // the Go toolchain AhdCode builds with, or ""
}

// Host describes this computer.
func Host(goos, goTool string) Environment {
	home, _ := os.UserHomeDir()
	return Environment{GOOS: goos, Getenv: os.Getenv, Home: home, GoTool: goTool,
		Command: func(name string, args ...string) (string, error) {
			output, err := exec.Command(name, args...).CombinedOutput()
			return string(output), err
		}}
}

// Minimums for an Android build.
const (
	minimumGoMinor  = 26 // the in-process SQLite engine's go directive
	minimumJDK      = 17 // the Android Gradle plugin's requirement
	minimumPlatform = 21 // the oldest Android API AhdCode targets
)

// Doctor checks the Android toolchain the way Ebitengine's gomobile finds it
// (ANDROID_HOME or the platform's default SDK folder; ANDROID_NDK_HOME or the
// newest NDK under the SDK's ndk folder), and on macOS Xcode for iOS. It
// reports whether an Android build has everything it needs.
func Doctor(env Environment) (checks []Check, androidReady bool) {
	androidReady = true
	add := func(name string, status Status, detail string) {
		checks = append(checks, Check{name, status, detail})
		if status == Missing && name != "Xcode (iOS)" {
			androidReady = false
		}
	}

	// Go.
	if env.GoTool == "" {
		add("Go", Missing, "no Go toolchain was found; install Go 1.26 or later")
	} else if version, err := env.Command(env.GoTool, "env", "GOVERSION"); err != nil {
		add("Go", Missing, "could not run "+env.GoTool)
	} else if minor, ok := goMinor(version); ok && minor < minimumGoMinor {
		add("Go", Missing, fmt.Sprintf("%s is too old; Android builds need Go 1.%d or later", strings.TrimSpace(version), minimumGoMinor))
	} else {
		add("Go", OK, strings.TrimSpace(version))
	}

	// JDK.
	if output, err := env.Command("javac", "-version"); err != nil {
		add("JDK", Missing, fmt.Sprintf("javac was not found; install a JDK %d or later", minimumJDK))
	} else if major, ok := jdkMajor(output); !ok || major < minimumJDK {
		add("JDK", Missing, fmt.Sprintf("%s; Android builds need JDK %d or later", strings.TrimSpace(lastLine(output)), minimumJDK))
	} else {
		add("JDK", OK, strings.TrimSpace(lastLine(output)))
	}

	// Android SDK.
	sdk := env.Getenv("ANDROID_HOME")
	source := "ANDROID_HOME"
	if sdk == "" {
		source = "the default location"
		switch env.GOOS {
		case "windows":
			sdk = filepath.Join(env.Home, "AppData", "Local", "Android", "sdk")
		case "darwin":
			sdk = filepath.Join(env.Home, "Library", "Android", "sdk")
		default:
			sdk = filepath.Join(env.Home, "Android", "Sdk")
		}
	}
	if !isDir(sdk) {
		detail := fmt.Sprintf("not found at %s (%s); install the Android SDK command-line tools and set ANDROID_HOME", sdk, source)
		if env.Getenv("ANDROID_HOME") == "" && env.Getenv("ANDROID_SDK_ROOT") != "" {
			detail += "; ANDROID_SDK_ROOT is set, but the Android build tools read ANDROID_HOME"
		}
		add("Android SDK", Missing, detail)
	} else {
		add("Android SDK", OK, sdk)
		if isFile(filepath.Join(sdk, "platform-tools", executable(env.GOOS, "adb"))) {
			add("platform-tools", OK, "adb")
		} else {
			add("platform-tools", Missing, `install "platform-tools" with sdkmanager`)
		}
		if level, ok := newestNumbered(filepath.Join(sdk, "platforms"), "android-"); ok && level >= minimumPlatform {
			add("Android platform", OK, fmt.Sprintf("android-%d", level))
		} else {
			add("Android platform", Missing, fmt.Sprintf(`install a platform such as "platforms;android-35" (API %d or later)`, minimumPlatform))
		}
		if version, ok := newestVersionDir(filepath.Join(sdk, "build-tools")); ok {
			add("build-tools", OK, version)
		} else {
			add("build-tools", Missing, `install "build-tools;35.0.0" with sdkmanager`)
		}
	}

	// NDK.
	if root := env.Getenv("ANDROID_NDK_HOME"); root != "" {
		if revision, ok := ndkRevision(root); ok {
			add("Android NDK", OK, revision+" (ANDROID_NDK_HOME)")
		} else {
			add("Android NDK", Missing, "ANDROID_NDK_HOME is "+root+", which holds no NDK")
		}
	} else if version, ok := newestVersionDir(filepath.Join(sdk, "ndk")); ok {
		if revision, ok := ndkRevision(filepath.Join(sdk, "ndk", version)); ok {
			add("Android NDK", OK, revision)
		} else {
			add("Android NDK", Missing, filepath.Join(sdk, "ndk", version)+" holds no NDK")
		}
	} else {
		add("Android NDK", Missing, `install an NDK such as "ndk;28.2.13676358" with sdkmanager; Ebitengine needs it for Android`)
	}

	// The binding tool.
	add("ebitenmobile", Info, "fetched at its pinned version (Ebitengine v2.10.2) through the Go module proxy when an Android application is first packaged")

	// bundletool, for App Bundles only.
	if path := env.Getenv("AHDCODE_BUNDLETOOL"); path == "" {
		add("bundletool", Info, "needed only for App Bundles (--format aab): download bundletool-all-<version>.jar from Google's bundletool releases and set AHDCODE_BUNDLETOOL to its path")
	} else if isFile(path) {
		add("bundletool", OK, path)
	} else {
		add("bundletool", Info, "AHDCODE_BUNDLETOOL is "+path+", which is not a file; App Bundles cannot be built")
	}

	// iOS.
	if env.GOOS != "darwin" {
		add("Xcode (iOS)", Info, "iOS builds need macOS with Xcode")
	} else if output, err := env.Command("xcodebuild", "-version"); err != nil {
		add("Xcode (iOS)", Missing, "xcodebuild was not found; install Xcode for iOS builds")
	} else {
		add("Xcode (iOS)", OK, strings.TrimSpace(firstLine(output)))
	}
	return checks, androidReady
}

func goMinor(version string) (int, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(version), "go1.")
	if !ok {
		return 0, false
	}
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	minor, err := strconv.Atoi(rest[:end])
	return minor, err == nil
}

var jdkVersion = regexp.MustCompile(`javac (\d+)(?:\.(\d+))?`)

// jdkMajor reads "javac 21.0.13" (and the old "javac 1.8.0_402").
func jdkMajor(output string) (int, bool) {
	match := jdkVersion.FindStringSubmatch(output)
	if match == nil {
		return 0, false
	}
	major, _ := strconv.Atoi(match[1])
	if major == 1 && match[2] != "" {
		major, _ = strconv.Atoi(match[2])
	}
	return major, true
}

func ndkRevision(root string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(root, "source.properties"))
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok && strings.TrimSpace(key) == "Pkg.Revision" {
			return strings.TrimSpace(value), true
		}
	}
	return "", false
}

func newestNumbered(directory, prefix string) (int, bool) {
	entries, err := os.ReadDir(directory)
	best, found := 0, false
	if err != nil {
		return 0, false
	}
	for _, entry := range entries {
		if number, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), prefix)); err == nil && entry.IsDir() && strings.HasPrefix(entry.Name(), prefix) && number >= best {
			best, found = number, true
		}
	}
	return best, found
}

func newestVersionDir(directory string) (string, bool) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return "", false
	}
	var versions []string
	for _, entry := range entries {
		if entry.IsDir() && len(entry.Name()) > 0 && entry.Name()[0] >= '0' && entry.Name()[0] <= '9' {
			versions = append(versions, entry.Name())
		}
	}
	if len(versions) == 0 {
		return "", false
	}
	sort.Slice(versions, func(a, b int) bool { return versionLess(versions[a], versions[b]) })
	return versions[len(versions)-1], true
}

func versionLess(a, b string) bool {
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for index := 0; index < len(left) && index < len(right); index++ {
		x, errX := strconv.Atoi(left[index])
		y, errY := strconv.Atoi(right[index])
		if errX != nil || errY != nil {
			if left[index] != right[index] {
				return left[index] < right[index]
			}
			continue
		}
		if x != y {
			return x < y
		}
	}
	return len(left) < len(right)
}

func executable(goos, name string) string {
	if goos == "windows" {
		return name + ".exe"
	}
	return name
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

// lastLine skips JVM notices such as "Picked up JAVA_TOOL_OPTIONS".
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

// Format renders the report as aligned text lines.
func Format(checks []Check, androidReady bool) string {
	var builder strings.Builder
	for _, check := range checks {
		fmt.Fprintf(&builder, "%-10s %-17s %s\n", "["+string(check.Status)+"]", check.Name, check.Detail)
	}
	if androidReady {
		builder.WriteString("\nThe Android toolchain is complete.\n")
	} else {
		builder.WriteString("\nThe Android toolchain is incomplete; install what is marked missing.\n")
	}
	return builder.String()
}
