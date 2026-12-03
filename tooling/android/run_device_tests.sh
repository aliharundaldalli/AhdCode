#!/usr/bin/env bash
# Runs AhdCode's Android tests on the one ARM64 phone connected to adb, with
# ARM64-only packages, and writes everything needed for the report into one
# folder: the test log, a PASS/FAIL summary, screenshots, and, if a test
# fails, the device's state for each test application.
#
#   tooling/android/run_device_tests.sh [results folder]
#
# Needs: Go 1.26+, a JDK 17+, the Android SDK and NDK (ANDROID_HOME), the
# phone in developer mode with USB debugging allowed for this computer.
# The tests install and remove test applications (dev.ahdcode.test.*),
# rotate the screen and switch keyboards for a while; the phone's own
# rotation and keyboard settings are put back afterwards.
set -euo pipefail

cd "$(dirname "$0")/../.."
out="${1:-android-arm64-results-$(date -u +%Y%m%dT%H%M%SZ)}"
adb="${ANDROID_HOME:?set ANDROID_HOME to the Android SDK}/platform-tools/adb"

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

mkdir -p "$out/screens"
{
  echo "date: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "commit: $(git rev-parse HEAD 2>/dev/null || echo unknown)"
  echo "model: $("$adb" shell getprop ro.product.manufacturer | tr -d '\r') $("$adb" shell getprop ro.product.model | tr -d '\r')"
  echo "android: $("$adb" shell getprop ro.build.version.release | tr -d '\r') (API $("$adb" shell getprop ro.build.version.sdk | tr -d '\r'))"
  echo "abis: $abis"
} > "$out/device.txt"
cat "$out/device.txt"

status=0
AHDCODE_TEST_ANDROID=1 AHDCODE_TEST_ANDROID_DEVICE=1 AHDCODE_TEST_ANDROID_TARGETS=android-arm64 \
  AHDCODE_TEST_SCREENSHOT_DIR="$PWD/$out/screens" \
  go test -count=1 -v -timeout 120m \
  -run 'TestAndroidAPKContents|TestAndroidReleaseAPK|TestAndroidDevice' ./internal/packaging \
  2>&1 | tee "$out/test.log" || status=$?

grep -E -- '^(--- (PASS|FAIL|SKIP)|ok|FAIL)' "$out/test.log" > "$out/summary.txt" || true
if [ "$status" != "0" ]; then
  for app in gui canvas keyboard sqlite release; do
    if "$adb" shell pm path "dev.ahdcode.test.$app" >/dev/null 2>&1; then
      tooling/android/collect_device_report.sh "dev.ahdcode.test.$app" "$out/report-$app" >/dev/null || true
    fi
  done
  tooling/android/collect_device_report.sh android "$out/report-device" >/dev/null || true
fi

echo
cat "$out/summary.txt"
echo
echo "results: $out (send this folder with the report)"
exit "$status"
