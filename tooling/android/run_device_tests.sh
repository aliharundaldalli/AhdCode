#!/usr/bin/env bash
# Runs AhdCode's Android tests on the one ARM64 phone connected to adb, with
# ARM64-only packages, and writes everything needed for the report into one
# folder. Written to be safe on a person's own phone:
#
#   - it shows what it will do and starts only after you type "yes";
#   - it touches nothing but AhdCode's own test applications
#     (dev.ahdcode.test.*) and five settings, which it saves first and puts
#     back on every exit (success, failure, Ctrl-C), then checks;
#   - no root, no bootloader, no system files, no other application's data,
#     no clearing of the device log, no permission changes;
#   - taps, keys and text are sent only while a test application has the
#     focus (never into another application, a notification or the lock
#     screen);
#   - reports keep only what concerns the test applications.
#
#   tooling/android/run_device_tests.sh [results folder]
#
# Needs: Go 1.26+, a JDK 17+, the Android SDK and NDK (ANDROID_HOME), the
# phone unlocked, with USB debugging allowed for this computer.
set -euo pipefail

cd "$(dirname "$0")/../.."
out="${1:-android-arm64-results-$(date -u +%Y%m%dT%H%M%SZ)}"
adb="${ANDROID_HOME:?set ANDROID_HOME to the Android SDK}/platform-tools/adb"
test_apps="dev.ahdcode.test.gui dev.ahdcode.test.canvas dev.ahdcode.test.keyboard dev.ahdcode.test.sqlite dev.ahdcode.test.release"
saved_settings="system accelerometer_rotation
system user_rotation
secure show_ime_with_hard_keyboard
secure default_input_method
secure enabled_input_methods"

# 1. Checks; nothing is changed yet.
devices="$("$adb" devices | awk 'NR > 1 && $2 != "" {print $1 " " $2}')"
if [ "$(printf '%s\n' "$devices" | grep -c .)" != "1" ]; then
  echo "connect exactly one phone; adb sees:" >&2
  printf '%s\n' "$devices" >&2
  exit 2
fi
case "$devices" in
  *" device") ;;
  *) echo "the phone is not ready for adb ($devices): unlock it and allow USB debugging" >&2; exit 2 ;;
esac
abis="$("$adb" shell getprop ro.product.cpu.abilist | tr -d '\r')"
case ",$abis," in
  *,arm64-v8a,*) ;;
  *) echo "this device is not ARM64 (ABIs: $abis)" >&2; exit 2 ;;
esac
focus="$("$adb" shell "dumpsys window | grep -E 'mCurrentFocus='" | tr -d '\r')"
case "$focus" in
  *NotificationShade*|*Keyguard*|*null*) echo "unlock the phone and close the notification shade first" >&2; exit 2 ;;
esac
for app in $test_apps; do
  if "$adb" shell pm path "$app" >/dev/null 2>&1; then
    echo "$app is already installed; it would be replaced and removed. If it is a leftover of an earlier AhdCode test run, remove it first:" >&2
    echo "  $adb uninstall $app" >&2
    exit 2
  fi
done

model="$("$adb" shell getprop ro.product.manufacturer | tr -d '\r') $("$adb" shell getprop ro.product.model | tr -d '\r')"
cat <<EOF
Phone: $model, Android $("$adb" shell getprop ro.build.version.release | tr -d '\r'), ABIs $abis

This run will, for about 30-60 minutes:
  - install, start, stop and finally remove AhdCode's test applications
    ($test_apps);
  - send taps, Back, Home, Delete and typed letters, only while one of them
    has the focus; keep the phone unlocked and do not use it meanwhile;
  - rotate the screen and switch the keyboard for some steps (the keyboards
    are turned off for about 20 seconds during one step);
  - change these settings, saved now and put back at the end, also after a
    failure or Ctrl-C:
$(printf '      %s\n' "$saved_settings")
  - take screenshots of the test applications, and read the device log
    without clearing it.
It does not use root, the bootloader, system files, other applications'
data or accounts, and changes no permissions.
Results go to: $out
EOF
printf 'Type "yes" to start: '
read -r answer
[ "$answer" = "yes" ] || { echo "not started"; exit 1; }

# 2. Save the settings, and put them back on every exit.
mkdir -p "$out/screens"
snapshot="$out/settings-before.txt"
: > "$snapshot"
while read -r namespace name; do
  value="$("$adb" shell "settings get $namespace $name" < /dev/null | tr -d '\r')"
  printf '%s\t%s\t%s\n' "$namespace" "$name" "$value" >> "$snapshot"
done <<< "$saved_settings"
restore() {
  echo
  echo "putting the phone's settings back and removing the test applications..."
  tooling/android/restore_device_settings.sh "$snapshot" | tee "$out/restore.txt" || {
    echo "the restore did not complete; reconnect the phone and run:" >&2
    echo "  tooling/android/restore_device_settings.sh $snapshot" >&2
  }
}
trap restore EXIT
trap 'exit 130' INT TERM HUP

{
  echo "date: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "commit: $(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "model: $model"
  echo "android: $("$adb" shell getprop ro.build.version.release | tr -d '\r') (API $("$adb" shell getprop ro.build.version.sdk | tr -d '\r'))"
  echo "abis: $abis"
} > "$out/device.txt"

# 3. The tests.
status=0
AHDCODE_TEST_ANDROID=1 AHDCODE_TEST_ANDROID_DEVICE=1 AHDCODE_TEST_PRIVATE_DEVICE=1 \
  AHDCODE_TEST_ANDROID_TARGETS=android-arm64 AHDCODE_TEST_SCREENSHOT_DIR="$PWD/$out/screens" \
  go test -count=1 -v -timeout 120m \
  -run 'TestAndroidAPKContents|TestAndroidReleaseAPK|TestAndroidDevice' ./internal/packaging \
  2>&1 | tee "$out/test.log" || status=$?

grep -E -- '^(--- (PASS|FAIL|SKIP)|ok|FAIL)' "$out/test.log" > "$out/summary.txt" || true
if [ "$status" != "0" ]; then
  for app in $test_apps; do
    if "$adb" shell pm path "$app" >/dev/null 2>&1; then
      tooling/android/collect_device_report.sh "$app" "$out/report-${app##*.}" >/dev/null || true
    fi
  done
fi

echo
cat "$out/summary.txt"
echo
echo "results: $out (screenshots show only the test applications; look at them before sending)"
exit "$status"
