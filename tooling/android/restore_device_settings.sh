#!/usr/bin/env bash
# Puts back the settings saved by run_device_tests.sh and removes AhdCode's
# test applications, then checks that every setting has its saved value.
# run_device_tests.sh calls it on every exit; run it by hand if the phone
# was disconnected during a run:
#
#   tooling/android/restore_device_settings.sh <results folder>/settings-before.txt
#
# It changes only the settings named in that file and removes only the
# packages named below; nothing else on the phone.
set -uo pipefail

snapshot="${1:?usage: restore_device_settings.sh <settings-before.txt>}"
adb="${ANDROID_HOME:?set ANDROID_HOME to the Android SDK}/platform-tools/adb"
test_apps="dev.ahdcode.test.gui dev.ahdcode.test.canvas dev.ahdcode.test.keyboard dev.ahdcode.test.sqlite dev.ahdcode.test.release"

if ! "$adb" get-state >/dev/null 2>&1; then
  echo "the phone is not connected; connect it and run:" >&2
  echo "  $0 $snapshot" >&2
  exit 2
fi

# Settings: namespace <TAB> name <TAB> value ("null" when it was not set).
while IFS=$'\t' read -r namespace name value; do
  [ -n "$namespace" ] || continue
  if [ "$value" = "null" ]; then
    "$adb" shell "settings delete $namespace $name" < /dev/null >/dev/null 2>&1
  else
    "$adb" shell "settings put $namespace $name '$value'" < /dev/null >/dev/null 2>&1
  fi
done < "$snapshot"

# The keyboard in use: enabling the saved keyboards (above) and choosing the
# saved default.
default="$(awk -F'\t' '$1 == "secure" && $2 == "default_input_method" {print $3}' "$snapshot")"
if [ -n "$default" ] && [ "$default" != "null" ]; then
  "$adb" shell "ime enable '$default'" >/dev/null 2>&1
  "$adb" shell "ime set '$default'" >/dev/null 2>&1
fi

for app in $test_apps; do
  if "$adb" shell pm path "$app" >/dev/null 2>&1; then
    "$adb" uninstall "$app" >/dev/null 2>&1 && echo "removed $app"
  fi
done

# Check.
status=0
while IFS=$'\t' read -r namespace name value; do
  [ -n "$namespace" ] || continue
  now="$("$adb" shell "settings get $namespace $name" < /dev/null | tr -d '\r')"
  if [ "$now" = "$value" ]; then
    echo "ok        $namespace $name = $value"
  else
    echo "DIFFERENT $namespace $name: now $now, was $value"
    status=1
  fi
done < "$snapshot"
for app in $test_apps; do
  if "$adb" shell pm path "$app" >/dev/null 2>&1; then
    echo "STILL INSTALLED $app"
    status=1
  fi
done
[ "$status" = 0 ] && echo "the phone's settings are as they were before the tests"
exit "$status"
