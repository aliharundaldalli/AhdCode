#!/usr/bin/env bash
# Install the Android SDK packages AhdCode's Android builds and tests use, into
# an empty folder, accepting exactly one license: Google's Android Software
# Development Kit License Agreement ("android-sdk-license"). The project owner
# reviewed and accepted it for this repository's CI on 2026-11-30; read it at
# https://developer.android.com/studio/terms before running this yourself.
#
#   tooling/android/install_sdk.sh <sdk-folder> [--emulator]
#
# --emulator also installs the emulator and a system image for this
# computer's processor (x86_64 on Intel and AMD, arm64-v8a on Apple silicon),
# under the same license. Linux x86-64 and macOS are supported. The script
# stops if any other license would be needed.
set -euo pipefail

SDK=${1:?usage: install_sdk.sh <sdk-folder> [--emulator]}
# The Android CLI refuses to unpack into a path with ".." in it.
mkdir -p "$SDK"
SDK=$(cd "$SDK" && pwd -P)
EMULATOR=${2:-}
IMAGE_ABI=x86_64
case "$(uname -s)-$(uname -m)" in
  Linux-x86_64)
    TOOLS_ZIP=commandlinetools-linux-16111833_latest.zip
    TOOLS_SHA1=e025545c62a8e64c7559119566a569fb1dec5f60 ;;
  Darwin-arm64)
    TOOLS_ZIP=commandlinetools-mac_arm64-16111833_latest.zip
    TOOLS_SHA1=ad03dc49bfacfd52c110b14104ea548b8a07e830
    IMAGE_ABI=arm64-v8a ;;
  Darwin-x86_64)
    TOOLS_ZIP=commandlinetools-mac_x86_64-16111833_latest.zip
    TOOLS_SHA1=112cf9618794a997ff273537d55bee02c22abffe ;;
  *) echo "install_sdk.sh supports Linux x86-64 and macOS" >&2; exit 2 ;;
esac
# The hash sdkmanager records for the accepted text of android-sdk-license.
LICENSE_HASH=24333f8a63b6825ea9c5514f83c2829b004d1fee

PACKAGES=("platform-tools" "platforms;android-35" "build-tools;35.0.0" "ndk;28.2.13676358")
if [ "$EMULATOR" = "--emulator" ]; then
  PACKAGES+=("emulator" "system-images;android-35;default;$IMAGE_ABI")
fi

mkdir -p "$SDK/cmdline-tools"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
curl -fsSL -o "$work/tools.zip" "https://dl.google.com/android/repository/$TOOLS_ZIP"
echo "$TOOLS_SHA1  $work/tools.zip" | shasum -a 1 -c -
unzip -q "$work/tools.zip" -d "$work"
rm -rf "$SDK/cmdline-tools/latest"
mv "$work/cmdline-tools" "$SDK/cmdline-tools/latest"

# Before anything is installed, every package must be one Google's repository
# lists under android-sdk-license. (This sdkmanager, the "Android CLI" one,
# records a package's license itself without asking, so its prompt cannot be
# relied on to stop a package under another license.)
curl -fsSL -o "$work/repository.xml" https://dl.google.com/android/repository/repository2-3.xml
curl -fsSL -o "$work/images.xml" https://dl.google.com/android/repository/sys-img/android/sys-img2-3.xml
python3 -I - "$work/repository.xml" "$work/images.xml" "${PACKAGES[@]}" <<'PY'
import sys
import xml.etree.ElementTree as ET
# sdkmanager installs from the stable channel (channel-0) by default.
stable = {}
for path in sys.argv[1:3]:
    for package in ET.parse(path).getroot().iter('remotePackage'):
        channel = package.find('channelRef')
        if channel is not None and channel.get('ref') == 'channel-0':
            refs = {use.get('ref') for use in package.iter('uses-license')}
            stable.setdefault(package.get('path'), set()).update(refs)
for name in sys.argv[3:]:
    found = stable.get(name)
    if not found:
        sys.exit(f'{name} has no stable release in Google\'s repository listing; nothing was installed')
    if found != {'android-sdk-license'}:
        sys.exit(f'{name} needs {sorted(found)}, not only android-sdk-license; nothing was installed')
    print(f'  {name}: android-sdk-license')
PY

# Record the acceptance of android-sdk-license, by the hash sdkmanager uses.
mkdir -p "$SDK/licenses"
printf '\n%s' "$LICENSE_HASH" > "$SDK/licenses/android-sdk-license"
# sdkmanager in these command-line tools is a wrapper of the Android CLI,
# which collects usage metrics unless told not to.
"$SDK/cmdline-tools/latest/bin/android" --no-metrics --sdk="$SDK" sdk install "${PACKAGES[@]}" < /dev/null

accepted=$(ls "$SDK/licenses")
if [ "$accepted" != "android-sdk-license" ]; then
  echo "unexpected licenses were accepted: $accepted" >&2
  exit 1
fi
echo "Installed into $SDK with only android-sdk-license accepted:"
for package in "${PACKAGES[@]}"; do echo "  $package"; done
