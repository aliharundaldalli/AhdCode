# AhdCode v3.0 — Phase 2: the first Android application

Date: 2026-12-01. Branch `feature/v3.0-mobile`. Guide: [Mobile](../../MOBILE.md).
Earlier phases: [Phase 1 review](phase-1-review.md).

**Result.** `ahdcode package app.ahd --target android-arm64` builds a signed
APK from an AhdCode GUI or Graphics program. On an Android 15 x86_64
emulator in CI, a GUI program, a Canvas program and a SQLite program run end
to end, driven only from outside (taps found by color in screenshots, key
events, Home, Back, killing the process). The ARM64 library is built and
inspected but has not run on an ARM64 device. Mobile support is **not**
complete: see §7.

## 1. License decision and toolchain

| Item | Record |
| --- | --- |
| Decision | The project owner reviewed the Android SDK License Agreement and accepted `android-sdk-license` for this environment and CI on 2026-11-30, through an interactive question. `android-sdk-preview-license` was not accepted |
| Text accepted | https://developer.android.com/studio/terms; the exact text from `repository2-3.xml` (16,962 characters, SHA-1 `9002c006f4b8d9a16e715a9fa4df30ddb8abf9d9`); sdkmanager's acceptance hash `24333f8a63b6825ea9c5514f83c2829b004d1fee` |
| Packages | cmdline-tools 16111833 (SHA-1 checked), platform-tools, `platforms;android-35`, `build-tools;35.0.0`, `ndk;28.2.13676358`; in CI also `emulator` and `system-images;android-35;default;x86_64`. All are under `android-sdk-license` in Google's stable channel |
| Installer | `tooling/android/install_sdk.sh` checks every package against Google's listing **before** installing and stops on any other license; afterwards it fails unless `licenses/` holds only `android-sdk-license` |
| Finding | These command-line tools' `sdkmanager` is a wrapper of the new "Android CLI", which records a package's license itself without asking (verified in a scratch folder), prints Google's terms and collects usage metrics by default. The installer therefore does not rely on the prompt, and installs with `android --no-metrics`. Before that change, the installs in this session ran the CLI with metrics on (its own settings file records `hasOptedIn: false`); no project data is in its command lines |
| Not in the application | No SDK or NDK file is copied into an APK (checked by `TestAndroidAPKContents`); nothing is installed silently by `ahdcode` |

`ahdcode doctor mobile` in this environment:

```text
[ok]       Go                go1.26.4
[ok]       JDK               javac 21.0.13.1
[ok]       Android SDK       /opt/android-sdk
[ok]       platform-tools    adb
[ok]       Android platform  android-35
[ok]       build-tools       35.0.0
[ok]       Android NDK       28.2.13676358
[info]     ebitenmobile      fetched at its pinned version (Ebitengine v2.10.2) through the Go module proxy when an Android application is first packaged
[info]     Xcode (iOS)       iOS builds need macOS with Xcode

The Android toolchain is complete.
```

## 2. What was built

| Part | Where |
| --- | --- |
| Window host on a phone: `mobile.SetGame` at init, non-blocking `Main`, `Lifecycle` (pause/resume to every surface), `Back` (close the top surface), `Frames`, `SetTrace` | `cmd/ahdgui/host/main_mobile.go`, `host.go`; desktop entry unchanged in `main_desktop.go` |
| Touch: the first finger is the pointer (tap = click, drag = drag, no hover); a desktop reports no touches | `cmd/ahdgui/touch.go`, `cmd/ahdgraphics/touch.go` |
| A Window fills the screen on a phone (`fillScreen`, set only by the mobile driver file) | `cmd/ahdgui/window.go`, `internal/build/inprocess.go` |
| Program as a library: `ahdapp` (generated package renamed, `Start`) and `ahdmobile` (`Start(files, cache)`, `OnPause`, `OnResume`, `Back`, `Frames`, `Trace`) | `internal/build/mobile.go` |
| APK without Gradle: `ebitenmobile bind`, aapt2, javac, d8, zip, `zipalign -P 16`, apksigner; debug key `~/.android/debug.keystore` | `internal/mobile/android.go` |
| Activity: safe-area insets (system bars, cutout, IME) as padding; lifecycle and Back forwarded; private files and cache folders; quick taps held until two frames have been drawn | `mainActivity` in `internal/mobile/android.go` |
| CLI: `package --target android-arm64[,android-x64]`, `--app-id`, `--version-code`, `--version-name` | `cmd/ahdcode/main.go`, `internal/packaging/android.go` |

## 3. Tests

| Test | Checks | Runs |
| --- | --- | --- |
| `cmd/ahdgui/host` (6) | stack order, reveal, hide, stop, failure, layout first; lifecycle reaches open and pending surfaces; Back closes one surface | everywhere, `-race` |
| `internal/mobile` (7) | application ids, manifest escaping and no permissions, activity order (Back key, tap hold, start, insets, lifecycle), AAR reading, APK assembly (stored libraries), the build steps in order with a given key, missing toolchain report | everywhere |
| `TestMobileWorkspaceLayout`, `TestRenamePackageMain` | the library layout of a phone build | everywhere |
| `TestAndroidPackageRules`, `TestAndroidPackageRefusesHelperModules` | refusals before any Android tool is needed | everywhere |
| `TestAndroidAPKContents` | AArch64 and x86-64 libraries, only Android system libraries needed, 16 KiB LOAD alignment, stored and page-aligned in the APK, manifest, signature, `zipalign -c -P 16` | `AHDCODE_TEST_ANDROID=1`: locally and CI |
| `TestAndroidDeviceGUI` | start; safe area (first control below the 128 px status bar); taps; hardware keyboard into a TextInput (`save 1 name=Ayse`); Home/return twice (each handler once); a second screen closed by Back and by its own button; Back on the last screen ends the program and the application | emulator, CI |
| `TestAndroidDeviceCanvas` | a 200×200 Canvas drawn 1080×1079 (proportions kept); taps report (0, 0) and (50, 50) | emulator, CI |
| `TestAndroidDeviceSQLite` | rows committed, process force-stopped, rows still there after restart; Back closes | emulator, CI |
| `TestWindowWaitedForInsideACallbackRunsItsCallbacks` | the defect D6 below, helper, in-process and evaluator; it times out without the fix | everywhere |

## 4. Defects found and fixed

| ID | Severity | Origin | Defect | Found by | Fix |
| --- | --- | --- | --- | --- | --- |
| D1 | BLOCKER (CI) | environment | The Android CLI refused to unpack into a path containing `..` | run 46505600593 | `796c080`: canonical SDK path |
| D2 | BLOCKER | Phase 2 | Every `adb` tap was lost: Ebitengine reads touch state once per frame and the emulator draws ~13 frames a second | run 46506076732 | `fa1c789`, `ddf302b`: the activity holds a lift until two frames have been drawn (max 500 ms) |
| D3 | MAJOR | Phase 2 | Back closed nothing: Ebitengine's view consumed `KEYCODE_BACK` | run 46551684053 | `cf86d94` |
| D4 | MAJOR | Phase 2 | Counting updates instead of frames still lost Canvas taps (60 updates a second, 4–5 per frame) | run 46553420276 | `ddf302b` |
| D5 | MINOR | `javac` | `BuildAPK` did not create javac's output folder | unit test | `5bad9a2` (before push) |
| D6 | MAJOR | **v2.12.0, all modes** | A Window opened and waited for inside another Window's callback never ran its callbacks: they waited for the GUI turn the outer callback held (deadlock) | emulator run 46556776527, then reproduced on the desktop with real windows (in-process) and confirmed in code against v2.12.0 | `dc83dd8`: the turn records its owner; a nested wait gives the turn back while idle and runs its callbacks on the owner's path |

Test defects fixed on the way: the GUI test matched the first "details
closed" when it meant the second; the Canvas test expected integers where the
program writes Reals; a color search could include the white status bar; the
device log could not be relied on after a failure (now read as a stream).

## 5. CI evidence (Android job)

| Run | Commit | Android job |
| --- | --- | --- |
| 46505600593 | `5bad9a2` | failure: SDK install (D1) |
| 46506076732 | `796c080` | APK build and contents pass; device tests fail (D2) |
| 46551684053 | `fa1c789` | taps, keyboard, lifecycle, SQLite persistence pass; Back (D3) |
| 46553420276 | `cf86d94` | SQLite passes end to end; Canvas taps (D4) |
| 46555063065 | `ddf302b` | diagnostics insufficient |
| 46556776527 | `3baadd8` | trace shows D6 |
| 46559548461 | `dc83dd8` | GUI and SQLite pass end to end; Canvas: second tap lost (R1) |
| 46560738089 | `92ebd61` | **success**: GUI, Canvas, SQLite pass |
| 46561821754 | `59bd89f` | **success**, each device test three times: 9 of 9 pass; the whole run (all 18 jobs) is green |

The other jobs of these runs (desktop core, native suites, real windows on
Linux/macOS/Windows, packaging, databases) are listed in each run; desktop
behavior is covered in §6.

## 6. Desktop regressions

Local (Linux x86-64, Go 1.26.4, Xvfb + Mesa), after the touch and host
changes and again after D6:

| Suite | Result |
| --- | --- |
| nested helper modules `vet` + `test -race` (ahdgui, ahdgui/host, ahdgraphics, ahdidentity, ahdplotview) | ok |
| `internal/build` in-process GUI/Graphics matrix, lifecycle, archive drift, real windows (`AHDCODE_TEST_REAL_WINDOWS=1`) | ok (305 s) |
| `ahdruntime` and `evaluator` with `-race`; `internal/build` GUI, task, lifecycle, dialog, real-window tests after D6 | ok (134 s, 6 s, 338 s) |
| `internal/mobile`, `internal/packaging`, `cmd/ahdcode`, `internal/initweb` | ok |

## 7. Risks and open items

| ID | Severity | Item |
| --- | --- | --- |
| R1 | MAJOR | Intermittent: in run 46559548461 the Canvas program lost its second tap; the same code passed in run 46560738089. Not explained yet. CI now runs each device test three times (run 46561821754: 9 of 9 passed), and the activity logs every touch event with `ahdcode_trace`, so the next occurrence shows where the tap stopped |
| R2 | MAJOR | No run on an ARM64 device or ARM64 emulator; the ARM64 library is checked by inspection only. The x86_64 emulator runs the x86-64 library built from the same source |
| R3 | MAJOR | The on-screen keyboard does not open for a TextInput (a hardware keyboard works). Phase 2 next step: Ebitengine's text input on the activity's view |
| R4 | MINOR | An Android build fetches `ebitenmobile`, gomobile and their dependencies through the Go module proxy (checksummed), unlike the offline desktop build |
| R5 | MINOR | Only one Android version (15, API 35) on one emulator profile was run |
| R6 | MINOR | Debug signing only; release signing and App Bundles are Phase 3 |
| R7 | MINOR | Rotation while running, multi-touch, IME composition and accessibility are not handled or not tested |
| R8 | MINOR | The emulator draws ~13 frames a second (software GL); performance on a phone is not measured (Phase 1 R9) |
| R9 | MINOR | Quick taps are held up to two frames before the release reaches the program |

## 8. Not verified

No ARM64 execution, no physical phone, no Android version other than 15, no
on-screen keyboard, no iOS.
