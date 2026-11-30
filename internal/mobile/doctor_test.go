package mobile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeEnvironment(t *testing.T, variables map[string]string, outputs map[string]string) Environment {
	t.Helper()
	return Environment{
		GOOS: "linux", Home: t.TempDir(), GoTool: "go",
		Getenv: func(name string) string { return variables[name] },
		Command: func(name string, args ...string) (string, error) {
			if output, ok := outputs[name]; ok {
				return output, nil
			}
			return "", errors.New("not found")
		},
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func statusOf(checks []Check, name string) Check {
	for _, check := range checks {
		if check.Name == name {
			return check
		}
	}
	return Check{}
}

func TestDoctorReportsAnEmptyMachine(t *testing.T) {
	env := fakeEnvironment(t, map[string]string{"ANDROID_SDK_ROOT": "/elsewhere"}, map[string]string{"go": "go1.25.5\n"})
	checks, ready := Doctor(env)
	if ready {
		t.Fatal("an empty machine was reported ready")
	}
	for name, fragment := range map[string]string{
		"Go": "too old", "JDK": "javac was not found", "Android SDK": "read ANDROID_HOME", "Android NDK": "install an NDK",
	} {
		if check := statusOf(checks, name); check.Status != Missing || !strings.Contains(check.Detail, fragment) {
			t.Fatalf("%s: %+v, want missing with %q", name, check, fragment)
		}
	}
	if check := statusOf(checks, "Xcode (iOS)"); check.Status != Info {
		t.Fatalf("Linux must report iOS as info, got %+v", check)
	}
}

func TestDoctorAcceptsACompleteAndroidToolchain(t *testing.T) {
	sdk := t.TempDir()
	write(t, filepath.Join(sdk, "platform-tools", "adb"), "")
	write(t, filepath.Join(sdk, "platforms", "android-34", "android.jar"), "")
	write(t, filepath.Join(sdk, "platforms", "android-35", "android.jar"), "")
	write(t, filepath.Join(sdk, "build-tools", "34.0.0", "aapt2"), "")
	write(t, filepath.Join(sdk, "build-tools", "35.0.0", "aapt2"), "")
	write(t, filepath.Join(sdk, "ndk", "27.3.13750724", "source.properties"), "Pkg.Desc = Android NDK\nPkg.Revision = 27.3.13750724\n")
	write(t, filepath.Join(sdk, "ndk", "28.2.13676358", "source.properties"), "Pkg.Desc = Android NDK\nPkg.Revision = 28.2.13676358\n")
	env := fakeEnvironment(t, map[string]string{"ANDROID_HOME": sdk},
		map[string]string{"go": "go1.26.4\n", "javac": "Picked up JAVA_TOOL_OPTIONS: x\njavac 21.0.13\n"})
	checks, ready := Doctor(env)
	if !ready {
		t.Fatalf("a complete toolchain was reported incomplete:\n%s", Format(checks, ready))
	}
	want := map[string]string{"Go": "go1.26.4", "JDK": "javac 21.0.13", "Android platform": "android-35", "build-tools": "35.0.0", "Android NDK": "28.2.13676358"}
	for name, detail := range want {
		if check := statusOf(checks, name); check.Status != OK || check.Detail != detail {
			t.Fatalf("%s: %+v, want ok %q", name, check, detail)
		}
	}
}

func TestDoctorVersionsAndNDKHome(t *testing.T) {
	if major, ok := jdkMajor("javac 1.8.0_402"); !ok || major != 8 {
		t.Fatalf("old JDK read as %d", major)
	}
	if !versionLess("9.0.0", "10.0.0") || versionLess("35.0.1", "35.0.0") {
		t.Fatal("versions compare as text")
	}
	ndk := t.TempDir()
	env := fakeEnvironment(t, map[string]string{"ANDROID_NDK_HOME": ndk}, map[string]string{"go": "go1.26.4"})
	checks, _ := Doctor(env)
	if check := statusOf(checks, "Android NDK"); check.Status != Missing || !strings.Contains(check.Detail, "holds no NDK") {
		t.Fatalf("an empty ANDROID_NDK_HOME: %+v", check)
	}
}
