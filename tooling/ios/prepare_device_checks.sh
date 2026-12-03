#!/usr/bin/env bash
# Builds AhdCode's four iOS test applications for a real iPhone or iPad,
# signed with your development identity and profile, and installs them on
# the device; then follow docs/qa/v3.0/ios-device-procedure.md by hand.
#
#   tooling/ios/prepare_device_checks.sh "<signing identity>" <profile.mobileprovision> <device UDID> <bundle prefix>
#
# <signing identity>  as `security find-identity -v -p codesigning` lists it,
#                     such as "Apple Development: Your Name (TEAMID)"
# <profile>           a development profile for <bundle prefix>.* that lists
#                     the device (a wildcard App ID covers all four apps)
# <device UDID>       as `xcrun devicectl list devices` lists it
# <bundle prefix>     your reverse-domain prefix, such as dev.example.ahdcode
#
# Needs macOS with Xcode and Go 1.26+. Nothing is uploaded anywhere; the
# applications are debug builds (no test hooks) and stay on your device.
set -euo pipefail

identity="${1:?usage: prepare_device_checks.sh <identity> <profile> <UDID> <bundle prefix>}"
profile="${2:?missing the provisioning profile}"
udid="${3:?missing the device UDID}"
prefix="${4:?missing the bundle prefix, such as dev.example.ahdcode}"
cd "$(dirname "$0")/../.."
out="ios-device-apps"
mkdir -p "$out"

go run ./cmd/ahdcode doctor mobile | grep -E "Go|Xcode"
for app in gui_app keyboard_app sqlite_app canvas_app; do
  go run ./cmd/ahdcode package "internal/packaging/testdata/android/$app.ahd" --target ios-arm64 \
    --app-id "$prefix.${app//_/}" --output "$out" \
    --sign-identity "$identity" --provisioning-profile "$profile"
  xcrun devicectl device install app --device "$udid" "$out/$app.ipa"
done

cat <<EOF

Installed on $udid: gui_app, keyboard_app, sqlite_app, canvas_app.
Next:
  1. Do the checks in docs/qa/v3.0/ios-device-procedure.md.
     To see what an application writes while you use it:
       xcrun devicectl device process launch --console --device $udid $prefix.keyboardapp
  2. If a check fails, before touching the device again:
       tooling/ios/collect_device_report.sh $udid 15 ios-report
EOF
