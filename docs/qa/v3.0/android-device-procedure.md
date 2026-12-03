# Running the Android tests on a real ARM64 phone

[Phase 2 QA report](phase-2.md) · [Mobile guide](../../MOBILE.md)

The CI runs the Android device tests on an x86_64 emulator. This procedure
runs the same tests on a physical ARM64 phone, which executes the APK's
`arm64-v8a` library, and adds the checks that only a person can make. It
takes about 20 minutes.

## What you need

- An ARM64 Android phone, Android 6.0 (API 23) or later, that you may
  install test applications on. The tests install and uninstall four
  applications with ids under `dev.ahdcode.test.` and briefly change two
  settings (screen rotation lock and rotation), which they restore.
- A computer with this repository, Go 1.26, a JDK 17+, and the Android SDK
  and NDK (`tooling/android/install_sdk.sh <folder>` installs them under
  Google's Android SDK License Agreement; read it first:
  https://developer.android.com/studio/terms). `ahdcode doctor mobile` must
  report the Android toolchain complete.
- A USB cable.

## Prepare the phone

1. Settings → About phone → tap "Build number" seven times (developer
   options).
2. Settings → System → Developer options → turn on "USB debugging". On some
   phones also turn on "USB debugging (Security settings)" or "Disable
   permission monitoring" so that `adb shell input` can tap.
3. Optional, faster runs: Developer options → set the three animation scales
   to "Animation off".
4. Connect the phone, accept the "Allow USB debugging?" prompt, unlock the
   screen and keep it on (Developer options → "Stay awake").

## Run the automated tests

```bash
export ANDROID_HOME=<sdk-folder>
```

```bash
"$ANDROID_HOME/platform-tools/adb" devices
```

The phone must be listed as `device` (not `unauthorized`), and it must be the
only device.

```bash
AHDCODE_TEST_ANDROID=1 AHDCODE_TEST_ANDROID_DEVICE=1 AHDCODE_TEST_ANDROID_TARGETS=android-arm64 AHDCODE_TEST_SCREENSHOT_DIR=$PWD/arm64-screens go test -count=1 -v -timeout 90m -run 'TestAndroidAPKContents|TestAndroidReleaseAPK|TestAndroidDevice' ./internal/packaging 2>&1 | tee arm64-test.log
```

This includes the release APK on the phone (`TestAndroidDeviceRelease`) and
the F3 reproduction (`TestAndroidDeviceBurstThenSave`: fast typing then
Save, 8 rounds with Back, rotation and the background). If any test fails,
collect the device's state at once, before touching the phone:

```bash
tooling/android/collect_device_report.sh dev.ahdcode.test.keyboard arm64-report
```

It writes the device and build details, the whole device log, the input
dispatcher's state (recent events, application-not-responding reports),
the windows, the input method and a screenshot; it changes nothing.

`AHDCODE_TEST_ANDROID_TARGETS=android-arm64` builds APKs with only the ARM64
library, so a pass cannot come from another ABI. Confirm the phone's ABI:

```bash
"$ANDROID_HOME/platform-tools/adb" shell getprop ro.product.cpu.abilist
```

Record for the report: phone model, Android version
(`adb shell getprop ro.build.version.release`), ABI list, `arm64-test.log`,
the screenshots, and the `arm64-report` folder of any failure.

What the tests check is listed in [phase-2.md §3](phase-2.md#3-tests). The
keyboard test opens the phone's own keyboard and types with key events; it
sends Turkish letters, emoji and composing text through the input method
connection of a test-only receiver that only `adb shell` can reach.

## Check by hand

Install the GUI test application once more and use it with your fingers:

```bash
go run ./cmd/ahdcode package internal/packaging/testdata/android/keyboard_app.ahd --target android-arm64 -o arm64-manual
```

```bash
"$ANDROID_HOME/platform-tools/adb" install -r arm64-manual/keyboard_app.apk
```

| # | Do | Expect |
| --- | --- | --- |
| 1 | Open "keyboard_app"; tap the cyan field | The phone's keyboard opens; the field stays visible above it |
| 2 | Switch the keyboard to Turkish (Gboard: globe key) and type "Ayşe Çığ" | The letters appear as typed |
| 3 | Type with a composing keyboard (Gboard Japanese or Chinese, or word suggestions) | Composing text appears underlined; choosing a candidate replaces it |
| 4 | Insert an emoji from the keyboard; press Backspace once | One emoji is removed whole |
| 5 | Tap Save | `adb logcat -s GoLog` shows `save 1 name=...` with exactly what you typed |
| 5a | Tap the cyan field; type a word fast with two thumbs; hold Backspace until about half is gone; tap Save | Every letter typed appears, in order; exactly the deleted letters are gone; `save N name=...` matches the screen |
| 5b | In the yellow field start a word with suggestions on (do not choose one); tap the cyan field; tap Save | The started word stays in the yellow field (`save N city=...`); the keyboard stays open while moving between the fields |
| 6 | Rotate the phone (rotation unlocked) | The screen is laid out again; the text is kept |
| 7 | Press Home, come back | `paused` and `resumed` in the log; the text is kept |
| 8 | Tap Save quickly five times; hold it for two seconds | Six more saves, each once; the held one when you lift the finger |
| 9 | On a phone with a notch or a punch-hole camera, in both orientations | Nothing is drawn under the camera cut-out or the system bars |
| 10 | With the keyboard open press Back; press Back again | The first closes the keyboard only; the second ends the application (`closed name=...`) |

## Report

Add the phone, Android version, ABI, test output, screenshots and the
manual table (with "as expected" or what happened) to phase-2.md under
"ARM64". A failure is reported as found, with the log; tests are not
changed to pass.
