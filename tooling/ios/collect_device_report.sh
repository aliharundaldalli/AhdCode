#!/usr/bin/env bash
# Collects what is needed to diagnose an AhdCode application on an iPhone or
# iPad after a check from docs/qa/v3.0/ios-device-procedure.md: the device's
# details, its system log for the last minutes (including the application's
# output), crash reports, and a screenshot. It reads only; it needs macOS
# with Xcode, and `log collect` needs administrator rights (sudo).
#
#   tooling/ios/collect_device_report.sh <device UDID> [minutes] [output folder]
#
# `xcrun devicectl list devices` shows the UDID.
set -euo pipefail

udid="${1:?usage: collect_device_report.sh <device UDID> [minutes] [output folder]}"
minutes="${2:-15}"
out="${3:-ios-report-$(date -u +%Y%m%dT%H%M%SZ)}"
mkdir -p "$out"

xcrun devicectl device info details --device "$udid" > "$out/device.txt" 2>&1 || true
xcrun devicectl device info apps --device "$udid" > "$out/apps.txt" 2>&1 || true
# The system log, with each AhdCode application's output and UIKit's
# messages; open it with Console.app.
sudo log collect --device-udid "$udid" --last "${minutes}m" --output "$out/device.logarchive" || \
  echo "log collect failed; save the log from Console.app instead" > "$out/log-collect-failed.txt"
# Crash reports (EXC_*, watchdog terminations such as 0x8badf00d).
xcrun devicectl device copy from --device "$udid" --domain-type systemCrashLogs --source / \
  --destination "$out/crashes" > /dev/null 2>&1 || echo "no crash reports copied" > "$out/crashes.txt"
xcrun devicectl device info displays --device "$udid" > "$out/displays.txt" 2>&1 || true

echo "wrote $out:"
ls -l "$out"
