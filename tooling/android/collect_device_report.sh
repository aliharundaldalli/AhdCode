#!/usr/bin/env bash
# Collects what is needed to diagnose an AhdCode test application on an
# Android phone: the device and build, the application's own log lines, the
# input dispatcher's and window manager's view of it, the input method
# state, and a screenshot if the application is on screen. It reads only;
# it changes nothing on the phone.
#
#   tooling/android/collect_device_report.sh <application id> [output folder] [--full]
#
# By default every file keeps only lines about that application, AhdCode's
# log tags and the system's own windows, so a report from a person's phone
# names no other application and holds none of its data. --full keeps the
# whole device log and window lists (for an emulator or a test phone).
set -euo pipefail

app="${1:?usage: collect_device_report.sh <application id> [output folder] [--full]}"
out="${2:-android-report-$(date -u +%Y%m%dT%H%M%SZ)}"
full="${3:-}"
adb="${ANDROID_HOME:?set ANDROID_HOME to the Android SDK}/platform-tools/adb"

"$adb" get-state >/dev/null
mkdir -p "$out"
pid="$("$adb" shell pidof "$app" | tr -d '\r' || true)"
# private keeps lines about the application, its process, AhdCode's tags
# and the system windows.
private() {
  if [ "$full" = "--full" ]; then
    cat
    return
  fi
  pattern="$app|AhdCode|GoLog|StatusBar|NavigationBar|Taskbar|InputMethod|ScreenDecor|NotificationShade|Keyguard"
  if [ -n "$pid" ]; then
    pattern="$pattern| $pid |\\( *$pid\\)"
  fi
  grep -E "$pattern" || true
}
{
  echo "collected: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "model: $("$adb" shell getprop ro.product.model | tr -d '\r')"
  echo "android: $("$adb" shell getprop ro.build.version.release | tr -d '\r') (API $("$adb" shell getprop ro.build.version.sdk | tr -d '\r'))"
  echo "abis: $("$adb" shell getprop ro.product.cpu.abilist | tr -d '\r')"
  echo "application: $app"
  echo "pid: $pid"
  "$adb" shell dumpsys package "$app" | grep -E "versionCode|versionName|pkgFlags|DEBUGGABLE|targetSdk|minSdk" || true
} > "$out/device.txt"

"$adb" logcat -d -v threadtime 2>&1 | private > "$out/logcat.txt"
"$adb" shell dumpsys input 2>&1 | private > "$out/input.txt"
"$adb" shell dumpsys window windows 2>&1 | private > "$out/windows.txt"
"$adb" shell dumpsys input_method 2>&1 | private > "$out/input_method.txt"
focus="$("$adb" shell "dumpsys window | grep -E 'mCurrentFocus='" | tr -d '\r')"
case "$focus" in
  *"$app/"*) "$adb" exec-out screencap -p > "$out/screen.png" 2>/dev/null || true ;;
  *) echo "no screenshot: the application was not on screen" > "$out/screen.txt" ;;
esac

echo "wrote $out:"
ls -l "$out"
