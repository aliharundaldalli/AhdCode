# AhdCode v3.0 — Phase 1 completion: in-process windows, Graphics, test independence

Date: 2026-11-30. Branch `feature/v3.0-mobile`. Design records:
[GUI engine decision](../../plans/v3.0-gui-engine-decision.md) ·
[pause/resume proposal](../../plans/v3.0-lifecycle-proposal.md).

## Commits

| SHA | Content |
| --- | --- |
| `aef8aca` | Three runtime tests made independent of order and chance (all present in v2.12.0) |
| `b2eef48` | `ahdgraphics`: core / window driver / process files, engine-free key names |
| `313477b` | In-process window driver: `cmd/ahdgui/host`, main-thread hand-over, Graphics in-process, full Ebitengine vendoring, matrix and real-window tests, CI jobs |
| `f5d4a49` | Pause/resume proposal; decision record updated |
| `dfec3c5` | Real-window tests hold keys down |
| `7c0c8ad` | GUI matrix compares modes directly where a script assumes Unix paths (Windows) |
| `23e1cd3` | Real-window race test drives itself |
| `8691639` | This report (results pending at that point) |

## What now works

`build.Options{InProcess: true, InProcessGUI: true}` builds a program in
which every Window, dialog and Canvas runs inside the program, with real OS
windows, and no AhdCode helper process is started (`strace -f -e execve`
showed only the program itself in the earlier headless prototype; the
in-process runs below point both helper overrides at nonexistent files).

- **Main thread and event loop.** Ebitengine permits one `RunGame` per
  process, on the main thread (verified in its source). `AhdMain` hands the
  main thread to `cmd/ahdgui/host` before the program body starts, only when
  the host is linked; the body runs on a goroutine. The loop starts with the
  first window, hides the OS window while nothing is open, and ends when the
  program does.
- **Several windows.** One OS window shows the newest open surface; closing
  it reveals the one beneath (verified with real windows: the same X window
  changes from "Second" 260×100 back to "First" 300×120). The program-visible
  contract — independent Windows, `isOpen`, `wait`, `close`, order of
  output — is the same as the helper mode; covered Windows cannot be clicked
  until they are on top. The helper mode stays the desktop default.
- **Callbacks.** The helper link, ordered event queue and one-at-a-time
  dispatch are the helper mode's own code; only the transport (pipes) and
  `runGame` (host) differ.
- **Dialogs.** In-process the GUI uses its drawn dialog on every OS (system
  dialogs need the main thread the loop owns). On Linux this is what the
  helper does too; on macOS and Windows it is a documented difference.
- **Graphics.** Split like the GUI; Canvases are surfaces of the same host.
- **Shutdown and errors.** User closing the OS window closes the top surface
  only. A surface panic is reported like a crashed helper. Without a display
  both modes report the same `GUIError`/`GraphicsError`.

## Defects found and fixed in this phase

| Severity | Origin | Defect | Fix |
| --- | --- | --- | --- |
| BLOCKER (in-process) | new code | A Canvas shown in the middle of a frame was drawn before Ebitengine laid it out: zero-sized image, panic (exit 2). Found by the real-window Canvas test | `313477b`: a surface is updated and drawn only after its Layout; unit test |
| MAJOR | v2.12.0 tests | `TestLiveOutputFlushesEveryLine` and two HTML asset tests failed under `-shuffle` (process-wide state left by other tests) | `aef8aca` |
| MINOR | v2.12.0 test | `TestPersistentSessionSurvivesANewStore` failed when a random session id contained "Ali" (≈1 in 6,400 runs) | `aef8aca` |
| — | test scenario | Windows: scripted dialog answers are Unix paths; both modes fail identically | `7c0c8ad` |
| — | test timing | Race-built keyboard-driven test timed out in CI; reproduced locally on one loaded CPU; same binary finishes with slower key pacing, so no hang | `23e1cd3` |

## Test independence audit

On a fixed tree (`f6bb0ae`):

| Check | Result |
| --- | --- |
| Every test run alone (compiled test binary, `-test.run '^Name$'`), 15 packages incl. `internal/build`, `cmd/ahdgui`, `cmd/ahdgraphics` | **1,682 tests, 0 failures** |
| All packages except `internal/build`, `-shuffle=101` and `-shuffle=202` | ahdruntime failed (6 and 5 failures: the three tests above, plus the session-id chance) |
| Same seeds on the `v2.12.0` tag | ahdruntime failed the same way → pre-existing |
| Nested helper modules, both seeds | ok |
| After `aef8aca`: ahdruntime with seeds 101, 202, 303, 404, 505 | ok |

CI now runs `ahdruntime`, `evaluator`, `sqliteengine` and `cmd/ahdcode` with
`-shuffle=on` in the core job, printing the seed on failure.

## Helper vs in-process comparison

| Test | What both modes must do |
| --- | --- |
| `TestGUIHelperAndInProcessModesAgree` (8) | form, editing, styles, widgets + scripted dialogs: fixed expected output (and identical behavior on Windows for the Unix-path dialog script) |
| `TestGraphicsHelperAndInProcessModesAgree` (4) | every Graphics operation and the Turtle: fixed expected output, **byte-identical PNG and SVG** |
| `TestInProcessKeepsSeveralWindowsIndependent` | two Windows and a Canvas |
| `TestNoDisplayFailsTheSameWayInBothModes` (Linux) | the same errors without a display |
| `TestRealWindowFormModesAgree` | real window, real keys (Tab, typing "Ayşe 1", Space): same output, **pixel-identical screenshot** |
| `TestRealWindowSeveralWindows` | two OS windows vs one stacked window, same program output |
| `TestRealWindowDialogModesAgree` | drawn confirm dialog answered by keyboard: same answer, pixel-identical |
| `TestRealWindowCanvasModesAgree` | Canvas shapes and text pixel-identical, timer ran, key event delivered |
| `TestRealWindowsUnderTheRaceDetector` | `-race` build, real windows: Canvas timer, Window timer committing 10 SQLite transactions, background task — no race, "saved 10" |
| `TestInProcessGUIAndSQLiteUnderTheRaceDetector` | `-race` build, headless: two Windows, a Canvas timer, callbacks committing to SQLite |
| `TestInProcessWindowingCompilesForDesktopTargets` | the in-process workspace builds for windows/amd64, darwin/arm64, linux/arm64 without cgo |
| `cmd/ahdgui/host` unit tests (4) | stack order, reveal, hide when empty, stop with the program, failure, layout-before-draw |

## Regression results

Local (Linux x86-64, Go 1.26.4, Xvfb + Mesa) on `313477b` (later commits
change tests only):

| Suite | Result |
| --- | --- |
| all packages except `internal/build`, `-shuffle=on` | ok, exit 0 |
| `go test ./internal/build` | ok, exit 0 |
| `-race`: ahdruntime, evaluator, sqliteengine | ok |
| nested modules `vet` + `test -race` | ok |
| real-window tests (`AHDCODE_TEST_REAL_WINDOWS=1`) | ok (then the race test was changed; re-run 2/2 ok) |
| `internal/build` with `-shuffle=on` | ok (1342 s), exit 0 |

GitHub Actions (CI, not local), run 46434173022 on `23e1cd3`: **success**
for all 16 jobs — core and static checks (with the new shuffled runtime
step), native build suite, macOS ARM64 and Windows x64 verification and
packaging (each now also running the headless helper/in-process matrix
natively), Linux ARM64 and macOS x64 acceptance, the new **Real windows
under Xvfb** job (form, several windows, dialog, Canvas parity and the
real-window race test), the four nested helper modules under `-race`,
targeted race, MySQL 8.4, PostgreSQL 17 and 18. Earlier runs on this phase's
commits failed and are explained above: 46427088123 (Windows Unix-path
dialog script; keyboard-timed race test) and 46428357841 (keyboard-timed
race test).

## Remaining issues

| Severity | Item |
| --- | --- |
| BLOCKER for Android/iOS | No mobile driver yet (host under `ebiten/v2/mobile`, touch, on-screen keyboard, safe area); no SDK/NDK/Xcode/device in this environment |
| MAJOR (decision) | `onPause`/`onResume` is a proposal only; it adds public API |
| MAJOR | Real windows verified on Linux (Xvfb) only. macOS and Windows run the headless in-process matrix natively in CI and the windowing workspace cross-compiles, but no real window was opened in-process there |
| MINOR | In-process dialogs are AhdCode's drawn dialog on macOS and Windows (system dialog in helper mode) |
| MINOR | Under extreme load a key tap shorter than one frame can be lost (Ebitengine samples key state per frame); same in helper mode |
| MINOR | `InProcessGUI` is not on the command line yet; exposing it is a decision |
| MINOR | From earlier phases: SIGKILL or a panic on another goroutine skips the SQLite engine close (journal recovery applies); no screen-reader support (U11) |

## Not verified

No Android or iOS build, emulator or device. No real in-process window on
macOS or Windows. The Xvfb tests use a software GL (Mesa) on Linux.
