#!/usr/bin/env bash
# Collects what is needed to diagnose an AhdCode application on an Android
# phone after a test or a manual check: the device and build, the whole
# device log, the input dispatcher's state (recent events, ANRs), the
# windows on screen, the input method, and a screenshot. It reads only; it
# changes nothing on the phone. Nothing it writes contains a signing key.
#
#   tooling/android/collect_device_report.sh <application id> [output folder]
#
# The application id is the one given to `ahdcode package --app-id`, such
# as dev.ahdcode.test.keyboard. ANDROID_HOME must point to the SDK.
set -euo pipefail

app="${1:?usage: collect_device_report.sh <application id> [output folder]}"
out="${2:-android-report-$(date -u +%Y%m%dT%H%M%SZ)}"
adb="${ANDROID_HOME:?set ANDROID_HOME to the Android SDK}/platform-tools/adb"

"$adb" get-state >/dev/null
mkdir -p "$out"
{
  echo "collected: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "model: $("$adb" shell getprop ro.product.model | tr -d '\r')"
  echo "android: $("$adb" shell getprop ro.build.version.release | tr -d '\r') (API $("$adb" shell getprop ro.build.version.sdk | tr -d '\r'))"
  echo "abis: $("$adb" shell getprop ro.product.cpu.abilist | tr -d '\r')"
  echo "application: $app"
  echo "pid: $("$adb" shell pidof "$app" | tr -d '\r' || true)"
  "$adb" shell dumpsys package "$app" | grep -E "versionCode|versionName|pkgFlags|DEBUGGABLE|targetSdk|minSdk" || true
} > "$out/device.txt"

"$adb" logcat -d -v threadtime > "$out/logcat.txt" 2>&1 || true
"$adb" shell dumpsys input > "$out/input.txt" 2>&1 || true
"$adb" shell dumpsys window windows > "$out/windows.txt" 2>&1 || true
"$adb" shell dumpsys input_method > "$out/input_method.txt" 2>&1 || true
"$adb" shell dumpsys activity activities > "$out/activities.txt" 2>&1 || true
"$adb" exec-out screencap -p > "$out/screen.png" 2>/dev/null || true
# Application-not-responding reports, if any were written.
"$adb" shell ls /data/anr 2>/dev/null > "$out/anr-files.txt" || echo "not readable without root" > "$out/anr-files.txt"

echo "wrote $out:"
ls -l "$out"
