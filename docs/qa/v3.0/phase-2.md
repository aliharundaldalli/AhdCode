# AhdCode v3.0 — Phase 2: the first Android application

Date: 2026-12-01. Branch `feature/v3.0-mobile`. Guide: [Mobile](../../MOBILE.md).
Earlier phases: [Phase 1 review](phase-1-review.md).

**Result (updated after the completion round, §10).** `ahdcode package
app.ahd --target android-arm64` builds a signed APK from an AhdCode GUI or
Graphics program. On an Android 15 x86_64 emulator in CI, GUI, Canvas,
SQLite and on-screen-keyboard programs run end to end, driven only from
outside, three times per run. Touch input is lossless (event queue). Defect
D7 is fixed at its root: a focused text field is edited through an
AhdCode-owned Android text field that is the single source of truth
(§10.1); 26 letters typed and 28 deleted milliseconds apart arrive whole and
in order (run 46861725463, 3 of 3). **Phase 2 is complete on the emulator;
it is not closed:** nothing has run on ARM64 hardware (no access; §9.4,
§10.5), and that decision is the owner's.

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

## 9. Stabilization round (2026-12-01)

Requested: the on-screen keyboard, the root cause of the lost Canvas tap
(R1), ARM64 execution, and a full regression. Commits `fabc434` to
`6f9d47c`.

### 9.1 Touch: root cause of R1 and the lossless queue

The chain was traced with timestamps in each layer (activity `touch` log,
host `touch event ... queued` and `... taken after`, program output):

- Ebitengine reads input **once per tick** (`readInputStateForTick`,
  internal/ui/context.go), and a frame can run **no tick** (it still draws).
  A press and release that both fall between two ticks are never seen.
- Both earlier fixes held the release on the Java side until the Go side had
  advanced (two updates, then two drawn frames). Neither can know whether a
  tick sampled the press: a frame already under way, or a frame without a
  tick, satisfies the count. In run 46559548461 the second Canvas tap left no
  host trace at all: it was present only between two samples. That is R1.
- Fix (`fabc434`): the activity reports every touch event, in order, to a
  queue in the window host (`host.Touch`, mapped to the shown image the way
  Ebitengine maps positions; `host.NextTouch`); a phone's window drivers take
  at most one press or release per tick. Nothing is held back or delayed, so
  a long press lasts exactly as long as the finger is down and a Button
  clicks when it lifts. Desktops have no queue and read the mouse as before.
- Evidence: unit tests (a tap shorter than a tick, a long press, queued
  taps, a second finger, cancel; mapping and overflow in the host); on the
  emulator the Canvas test (two taps, five taps in one command, a tap after
  coming back from the background) passed 3/3 in runs 46659437279,
  46668377534, 46672856053, 46677136120 and 46681058889, and the GUI test
  (three quick taps, a 1.2 s long press counted once, after release) 3/3
  in runs 46668377534 onwards. Every touch the view received was queued and
  taken within 1–97 ms. One Canvas failure (run 46663884826) was a tap sent
  during the launcher's transition back: the activity never received it;
  the test now waits for the Canvas to be steadily on screen, as a person
  would.

### 9.2 The on-screen keyboard

- Implementation: `cmd/ahdgui/ime.go` (engine-free model side: session
  text, commits typed or replacing the text around the caret, composing text
  drawn underlined at the caret and never stored, closing the keyboard
  takes the focus) and `cmd/ahdgui/ime_mobile.go` (phone builds only:
  Ebitengine's `exp/textinput` Composer). The TextInput, PasswordInput and
  TextArea API is unchanged; a password's text is never given to the input
  method. Desktop builds do not compile the phone file.
- Unit tests (`TestIME*`, 5): Turkish letters, emoji with skin tone, control
  characters dropped, replacement (Backspace, correction), a program change
  under a session, composition shown not stored, limits, keyboard closed.
- Emulator (`TestAndroidDeviceKeyboard`, run 46681058889, 2 of 3 and run
  46687976364/46693981461 up to the fast-typing step): the keyboard opens
  on a tap (`mInputShown=true`), the screen is laid out above it (411×761 to
  411×466 points), key events type and delete, Turkish letters and emoji are
  committed, composing text is replaced by a commit and kept when the focus
  moves, two UTF-16 units deleted remove an emoji's skin tone, Back closes
  only the keyboard, the text survives rotation (landscape 817×331) and the
  background with the keyboard open, and Back then ends the program.
- How the test types Unicode and composes: adb cannot, so device-test APKs
  (never release APKs; `TestAndroidAPKContents` checks) carry a receiver
  that acts on the focused view's `InputConnection`, reachable only with
  `android.permission.DUMP` (adb shell). For those steps the system keyboard
  is disabled: it re-marks the word at the caret as composing after every
  change, concurrently with the test (run 46672856053). Real keyboards' own
  behavior is in the phone procedure's manual checks.

### 9.3 Defect D7 (MAJOR; fixed in §10.1): letters lost when keys arrive milliseconds apart

- Symptom: typing 26 letters in one `adb shell input text` command lost one
  to three letters, or put one out of order, in most repetitions (runs
  46687976364, 46693981461, 46699323956). The same in the GUI test when
  'Ayse' was typed in one command (run 46699323956: 'Ay').
- Cause, from the trace: Ebitengine v2.10.x (unchanged up to v2.10.6) ends
  the input method session at each commit, starts the next, and reseeds its
  hidden EditText for each session asynchronously on the UI thread. When
  several commits are handled in one tick, a seed computed before later
  letters were known is applied after the keyboard had typed them into the
  buffer; the next report is then diffed against a newer baseline and read as
  their deletion: `commit 0 bytes, replaced before true, kept 2+0 bytes of
  4+0; field now 2 runes`. No call on an inactive input connection was
  logged.
- Tried and reverted: a copy of Ebitengine's binding tool whose EbitenView
  applies only the newest pending seed and skips seeds equal to the buffer
  (`4714c5c`, reverted in `94760c2`). It did not fix the loss (the stale seed
  is often the newest one requested at that moment) and showed a new symptom
  (a letter out of order), so it is not shipped.
- Scope: keys a few milliseconds apart: a hardware keyboard's auto-repeat,
  a barcode scanner acting as a keyboard, injected input. Typing at a
  person's speed (keys about 150 ms apart) passes; taps on the on-screen
  keyboard were not measured separately.
- Next: report it to Ebitengine with the trace; a fix belongs in how the
  platform buffer is reseeded (only when the program changed the text, not
  after every commit). The keyboard test keeps its strict 26-letter check, so
  the Android job stays red until D7 is fixed.

### 9.4 ARM64 execution: no access

| Where | Finding | Evidence |
| --- | --- | --- |
| This environment | x86-64, no `/dev/kvm`, no attached computer or phone | `list_computer_folders`: none |
| GitHub `ubuntu-24.04-arm` | `aarch64`, no `/dev/kvm`; Google publishes no emulator for Linux ARM64 hosts | Linux ARM64 KVM probe, runs 46659813667 onwards |
| GitHub `macos-15` | "Apple M1 (Virtual)", no `kern.hv_support`; the arm64-v8a emulator fails with `HVF error: HV_UNSUPPORTED` | run 46659813667; the job now records the probe and skips the emulator |

The ARM64 library is built and checked by `TestAndroidAPKContents` (AArch64
ELF, Android system libraries only, 16 KiB alignment). No ARM64 code has been
executed. [android-device-procedure.md](android-device-procedure.md) runs
the same device tests on a phone (`AHDCODE_TEST_ANDROID_TARGETS=android-arm64`)
and lists the manual checks.

### 9.5 Other findings in this round

| ID | Severity | Finding | Fix |
| --- | --- | --- | --- |
| D8 | MINOR | The in-process GUI archive drifted from `host.go` after a later edit (caught locally by `TestGUIArchiveMatchesTheHelpers`) | `5b56038` |
| D9 | MINOR | `touch.go` (imports Ebitengine) was listed as a core file | moved to the window driver lists; `TestGUIArchiveCoresAreEngineFree` added |
| T1 | — | Device-test robustness: a tap read from a frame drawn while the keyboard was closing; a keyboard hidden because the emulator reports a hardware keyboard; tests leaving a setting changed; a trace line reused | stable positions; `show_ime_with_hard_keyboard` set and restored as found; `forget()` |
| F1 | unexplained, once | Linux ARM64 acceptance: `TestPrivateAvatarAuthorizationNative`'s restarted HTTP program did not answer within 5 s (run 46663884826); 15 local runs, 15 under CPU load and 60 timed starts (max 47 ms) did not reproduce it; the next runs passed | none; watched |
| F2 | unexplained, once | Xvfb: the helper-mode form lost typed text once (run 46684764949; Tab keys around it arrived); passed in every other run | typing now logs the focused window and xdotool's time |

### 9.6 Regression

Local (Linux x86-64, Go 1.26.4):

| Suite | Result |
| --- | --- |
| All packages except `internal/build`, `-shuffle=on` (Web, PWA, HTTP, SQLite, LSP, packaging, mobile, CLI) | ok |
| `ahdruntime`, `evaluator`, `sqliteengine` with `-race` | ok |
| Nested helper modules, `-race -shuffle=on` | ok |
| `internal/build` GUI, task, lifecycle, nested wait (`dc83dd8`), dialogs, in-process matrix, real windows under Xvfb | ok (338 s, 371 s) |

CI on `6f9d47c`, run 46704420562: 19 of 20 jobs succeed, including core
and static checks (with the shuffled runtime step), the native build suite,
macOS ARM64/x64, Windows x64 and Linux ARM64 verification and packaging,
real windows under Xvfb and on macOS and Windows, the nested helper modules
under `-race`, targeted race coverage, MySQL 8.4 and PostgreSQL 17/18. The
Android job fails on D7 only: GUI 3/3, Canvas 3/3, SQLite 3/3, APK contents
pass; the keyboard test fails 3/3, twice at the 26-letter check ('m' moved
to the end; 'd' lost) and once when a commit and a deletion sent a few
milliseconds apart through the input connection were followed by a stale
state that re-added the deleted skin tone. All three are D7.

### 9.7 Readiness for Phase 3

Not yet. Phase 3 (release signing, App Bundles, iOS) can start in
parallel, but Phase 2 should not be declared closed while D7 is open and
before the device tests have run once on an ARM64 phone with the procedure.

## 10. Completion round (2026-12-02)

### 10.1 D7: root cause and fix

Root cause (§9.3): Ebitengine's `exp/textinput` Composer ends its session at
every commit and reseeds its hidden EditText asynchronously; a seed computed
before later keys were known overwrites them, and the next commit is
computed as a difference against that stale copy. Two copies of the text,
synchronized by diffs, is the defect; reapplying the reverted seed patch
(`4714c5c`) would not remove it, and it was not reapplied.

Fix (`6fccef8`, corrected by `69183fe`), in the mobile binding layer only;
the language, the desktop drivers and Ebitengine are unchanged:

- **One source of truth.** While a GUI text field has the focus, an
  invisible EditText created by the generated activity holds its text. The
  keyboard edits it as any Android text field. `exp/textinput` is no longer
  used.
- **Whole snapshots, never diffs.** After every settled change (text
  watcher, selection, and the composing-only input connection operations)
  the EditText reports text, selection and composing region in UTF-16; the
  bridge (`cmd/ahdgui/ime.go`, engine-free) applies the newest one as is.
- **Seeding only when needed.** Text goes to the EditText only when a field
  takes the focus or the program changes the field's text; a tap moves only
  the selection. Every request has a generation; snapshots from before the
  latest text are dropped (the program's text wins, as on a desktop), those
  after it change the text, only the latest generation moves the caret.
- **Session lifecycle.** Losing the focus stops the EditText: composing is
  finished, a last snapshot and `stopped` are reported, and the old field
  keeps taking its snapshots until then. Showing another screen stops it
  (`host.stopTextOnScreenChange`). Back with the keyboard open reports
  `ended` and the field gives up the focus. Event queue: `host/text.go`.

### 10.2 Defects found in this round

| ID | Severity | Finding | Fix |
| --- | --- | --- | --- |
| D10 | MAJOR (data) | Run 46856604317, keyboard test 3/3: with the keyboard open, Home made the pause handler read `…😀👍` without the final `ö`. On focus the system keyboard marks the word at the caret as composing again; the first design (`6fccef8`) kept composing text out of the value. | `69183fe`: the value is the EditText's whole text, as on Android; the composing region is only underlined. Regression test `TestIMEBridgeRecomposingKeepsText` |
| D11 | MINOR | Run 46856604317: `TestDocumentationBundleMatchesCanonicalDocs` failed; `docs/MOBILE.md` changed without regenerating the bundle | `e23bb60` |
| I1 | infrastructure | Run 46861725463: the two exploratory `macos-15` jobs were never started ("not acquired by Runner of type hosted … capacity constraints") and were cancelled after 15 minutes; no test ran in them | re-run of those jobs, §10.4 |

Behavior change from D10: a TextArea now shows the text being composed
(without an underline) instead of hiding it until it is committed.

### 10.3 Tests added

| Test | Checks |
| --- | --- |
| `TestIMEBridgeFastKeysLoseNothing` | 26 keys applied 1, 3 or 26 per tick: all arrive in order, the text is given once |
| `TestIMEBridgeRapidDeletion` | deletions across Turkish letters, an emoji with a skin tone and a surrogate pair |
| `TestIMEBridgeUTF16Indices` | UTF-16 ↔ rune indices; an index inside a surrogate pair never splits it |
| `TestIMEBridgeComposition`, `TestIMEBridgeRecomposingKeepsText` | composing text is part of the value and underlined; re-composing committed text keeps it |
| `TestIMEBridgeFocusChangeKeepsText` | focus to another field while composing; in-flight snapshots reach the old field; the program reads the text at once |
| `TestIMEBridgeCaretMove`, `TestIMEBridgeProgramChange`, `TestIMEBridgeLimits`, `TestIMEBridgeActions`, `TestIMEBridgeScreenChange`, `TestIMEBridgeUndo` | caret taps, program changes, field limits, Enter/Tab/Back, screen changes, undo |
| `TestText*` (host) | generations, queue order, `ended` atomic with its event, bounded queue, stop on screen change |
| `TestAndroidDeviceKeyboard` (extended) | a second field: composing text kept across a text-to-text focus move; 28 Delete keys in one command; the 26-letter check unchanged |

No test was removed or loosened. The composition unit tests now expect the
composing text in the value (D10); the device expectations only grew.

### 10.4 CI evidence

Run 46861725463 on `69183fe`:

- Android job: `TestAndroidAPKContents` and the four device tests, `-count=3`:
  GUI 3/3, Canvas 3/3, Keyboard 3/3, SQLite 3/3. Each keyboard repetition
  wrote `save 7 name=Aysşe Çığ ğüİı 😀👍öabcdefghijklmnopqrstuvwxyz`,
  `save 8 name=Aysşe Çığ ğüİı 😀` and `save 4 city=Konya`, and logged 0
  calls on an inactive input connection.
- Core tests and static checks, native build suite, Windows x64, macOS
  ARM64 and x64, Linux ARM64, real windows under Xvfb and on Windows, nested
  helper modules, targeted race coverage, MySQL 8.4, PostgreSQL 17/18:
  success.
- Exploratory `macos-15` jobs (re-run after I1): the ARM64 emulator probe
  succeeded; the real-window job was still running when this was written
  and is not counted until it finishes.

Local (Linux x86-64, Go 1.26.4): `internal/build` ok (1300 s, CI timeout);
`cmd/ahdgui` and `host` with `-race -shuffle=on` ok; `internal/mobile`,
`internal/packaging` (including the APK build), `internal/initweb`,
`cmd/ahdgraphics` ok.

### 10.5 ARM64

Unchanged from §9.4: no ARM64 phone or ARM64 emulator is reachable from
this environment or from hosted CI, so no ARM64 code has run, and no ARM64
result is reported as passing. The procedure
([android-device-procedure.md](android-device-procedure.md)) runs the same
device tests on a phone and adds two hand checks for this round (fast
typing with held Backspace; a half-typed word kept when moving between
fields).

### 10.6 Readiness

Phase 2 is complete on the x86_64 emulator; every CI job of run
46861725463 that has finished is green (§10.4). It should be closed only after the procedure has run once on an
ARM64 phone; that needs a phone and is the owner's decision. Phase 3
(release signing, App Bundles, iOS) can start in parallel.
