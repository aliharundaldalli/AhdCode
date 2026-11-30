# AhdCode v3.0 — Phase 1 independent QA review pack

Prepared 2026-11-30 on `feature/v3.0-mobile` for a reviewer who did not
build Phase 1. Every claim below names the code, the test that checks it, and
how to reproduce it. Phase reports: [phase-0](phase-0.md),
[phase-1](phase-1.md), [phase-1-gui](phase-1-gui.md),
[phase-1-window](phase-1-window.md). Design records:
[mobile architecture](../../plans/v3.0-mobile-architecture.md),
[GUI engine decision](../../plans/v3.0-gui-engine-decision.md),
[pause/resume](../../plans/v3.0-lifecycle-proposal.md).

## 1. Scope

Phase 1 adds an **experimental** in-process runtime: SQLite, GUI and
Graphics can run inside the compiled program instead of in the `ahdsqlite`,
`ahdgui` and `ahdgraphics` helper processes, which phones cannot start. The
default build, the helpers, and the language are unchanged except for two
additive functions, `GUI.onPause` and `GUI.onResume`.

| Surface | Status |
| --- | --- |
| `ahdcode build/package --inprocess` (SQLite only) | on the command line, documented as experimental |
| `build.Options.InProcessGUI` (GUI + Graphics in-process) | internal API only; not on the command line |
| `GUI.onPause` / `GUI.onResume` | public, additive; never called on a desktop |
| Helper mode | default, unchanged; real multi-window behavior on the desktop |

## 2. Risk register

Severity: BLOCKER stops Phase 2 or release, MAJOR needs work or a decision
before general availability, MINOR is accepted and documented. "Origin"
separates what Phase 1 introduced from what v2.12.0 already had.

| ID | Area | Risk | Severity | Origin | State | Evidence |
| --- | --- | --- | --- | --- | --- | --- |
| R1 | Mobile | No mobile window driver (touch, on-screen keyboard, safe area, platform pause/resume source) | BLOCKER for Android/iOS | open | Phase 2 | — |
| R2 | Mobile toolchain | Android SDK/NDK install needs acceptance of Google's SDK license; not done in this session | BLOCKER for Phase 2 here | environment | awaiting owner decision | §9 |
| R3 | macOS / Windows | Real in-process windows verified in CI by a self-driven program (output identical to the helper on both); keyboard input and screenshot comparison there are not automated | MINOR | open | §8 | `TestRealWindowSelfDrivenModesAgree` |
| R12 | macOS | In-process, the OS's own window messages (Core Animation's failed Metal drawable allocations on the hosted VM) reach the program's standard error; the helper prints the same but its standard error is discarded | MINOR | Phase 1 | documented | §8 |
| R4 | Desktop contract | In-process shows several Windows as a stack in one OS window, unlike the helper's separate windows | MAJOR (decision) | Phase 1 by design | experimental, not on the CLI | `TestRealWindowSeveralWindows` |
| R5 | Dialogs | In-process uses AhdCode's drawn dialog on macOS/Windows (system dialog in helper mode) | MINOR | Phase 1 by design | documented | `TestRealWindowDialogModesAgree` |
| R6 | Lifecycle | The pause handler has no time limit yet (proposal rule 4) | MINOR | Phase 1 | open | proposal |
| R7 | Input | Under extreme load a key tap shorter than one frame can be lost (Ebitengine samples per frame) | MINOR | Ebitengine, both modes | documented | §5.6 |
| R8 | SQLite | SIGKILL or a panic on another goroutine skips the engine close; SQLite's journal rolls back at next open | MINOR | Phase 1 | documented | §5.4 |
| R9 | Rendering | Full-frame software rendering at phone size: 8.8 ms and 10 MB allocated per redraw (one sample) | MINOR | v2.12.0 design | Phase 2 work | phase-1-gui |
| R10 | Accessibility | Self-drawn widgets have no screen-reader support | MINOR | v2.12.0 | deferred (U11) | — |
| R11 | Toolchain | `--inprocess` with SQLite needs Go 1.26 (ordinary programs 1.25) | MINOR | Phase 1 | `BCK006` before building | `TestInProcessExplainsAnOldGoToolchain` |
| F1 | GUI fonts | Shared x/image faces raced across Windows in one process | was BLOCKER | v2.12 design | fixed `4a69804` | `TestConcurrentWindowsRenderIndependently` (-race) |
| F2 | Host | New Canvas drawn before layout: zero-sized image, panic | was BLOCKER | Phase 1 | fixed `313477b` | host unit test, real-window Canvas test |
| F3 | SQLite client | `started` flag left a nil encoder after a fixture reset | was MAJOR | Phase 1 | fixed `b69fb36` | `go test -run TestSQLite ./internal/backend/golang/ahdruntime` |
| F4 | SQLite signals | SIGTERM/Ctrl+C skipped the engine close; then a race exited 1 before the signal | was MINOR | Phase 1 | fixed `b69fb36` | `TestSQLiteInProcessClosesConnectionsOnSIGTERM` |
| F5 | Tests | Three ahdruntime tests depended on order or chance | was MAJOR | v2.12.0 | fixed `aef8aca` | §7 |
| F6 | Tests | Two test helpers leaked a 15 MB `ahdsqlite` build per run in the temp directory | was MINOR | v2.12.0 | fixed (this commit) | `TestMain` in ahdruntime and build |
| F7 | Evaluator | Lifecycle state leaked between evaluator sessions in one process | was MINOR | Phase 1 | fixed `5c9ad79` | `TestLifecycleEvaluatorAndBothNativeModesAgree` |
| F8 | JSON | Escaped surrogate pairs rejected/corrupted, both runtimes | was MAJOR | v2.12.0 | fixed `a54a4fb` | three surrogate tests |
| F9 | Host | The host forced the window visible at start-up, overriding Ebitengine's own first appearance, and kept presenting frames with nothing drawn | was MINOR | Phase 1 | fixed `8b51571`, `69b4c81` | macOS trace in CI |

## 3. How to reproduce

Go 1.26.4 on PATH (`go version`). Linux for the real-window tests, with
`Xvfb`, Mesa (`libgl1-mesa-dri`), `xdotool` and ImageMagick.

```bash
go test -count=1 ./internal/build -run 'InProcess|ModesAgree|Lifecycle|SQLiteHelper|GUIArchive'
```

```bash
go test -count=1 -race ./internal/backend/golang/ahdruntime ./internal/sqliteengine
```

```bash
go -C cmd/ahdgui test -count=1 -race ./...
```

```bash
Xvfb :99 -screen 0 1280x1024x24 +extension GLX &
DISPLAY=:99 AHDCODE_TEST_REAL_WINDOWS=1 go test -count=1 -v -run TestRealWindow ./internal/build
```

```bash
go test -count=1 -shuffle=on ./internal/backend/golang/ahdruntime ./internal/evaluator ./cmd/ahdcode
```

## 4. Event loop and main thread

- **Claim.** Ebitengine allows one `RunGame` per process, on the main thread
  (`ebiten/v2@v2.10.2/run.go`, "Don't call RunGame ... twice"). In-process,
  `AhdMain` hands the main thread to `cmd/ahdgui/host` (`AhdMainThreadHost`,
  set only by the generated `ahdcode_windowing_inprocess.go`); the program
  body runs on a goroutine; the loop starts at the first window, hides the OS
  window while nothing is open, and ends with the program.
- **Code.** `cmd/ahdgui/host/host.go`; `internal/backend/golang/ahdruntime/ahdruntime.go` (`AhdMain`); `internal/build/inprocess.go` (`linkWindowing`).
- **Tests.** host unit tests (stack, reveal, hide, stop, failure,
  layout-before-draw); `TestRealWindowSelfDrivenModesAgree` (window → Canvas →
  window again: the loop survives an empty stack); `TestNoDisplayFailsTheSameWayInBothModes`.
- **Review suggestions.** Every program without the host must behave as
  before: check that `AhdMainThreadHost` stays nil for them (the generated
  hook file is only written by `linkWindowing`). Check `host.Main` returns only
  after the program goroutine finished.

## 5. Areas

### 5.1 Callback order

The helper link, bounded ordered event queue and one-at-a-time dispatch are
the helper mode's own code (`helperlink.go`), so order is identical by
construction; only the transport (`ahdStartInProcessLink`, `io.Pipe`) differs.
Tests: all `…ModesAgree` matrices compare fixed expected output, which fixes
the order; lifecycle tests fix the order of pause/resume against clicks and
ticks.

### 5.2 Screen stack (in-process only)

The newest open surface is shown; closing it reveals the one beneath; the OS
close button closes only the top surface. Real-window test: one X window id
shows "Second" (260×100) then "First" (300×120). Program-visible contract
(`isOpen`, `wait`, order) is the same as the helper's; covered Windows cannot
be clicked. Review: R4.

### 5.3 Graphics

Same split and host. Evidence: byte-identical PNG and SVG in both modes
(`TestGraphicsHelperAndInProcessModesAgree`), pixel-identical real-window
Canvas (`TestRealWindowCanvasModesAgree`). The rasterizer's shared font buffer
was already mutex-guarded.

### 5.4 SQLite close and data integrity

Engine close at normal exit (`ahdSQLiteCloseInProcess`, exit hook) and on
SIGINT/SIGTERM (`ahdSQLiteWatchSignals`: close, block further calls,
re-raise the same signal; exit status 143 unchanged). Tests: rollback of an
open transaction and no journal left after exit and after SIGTERM (run 3× in
a row), concurrent calls, close during calls, engine panic as a permanent
failure, rollback semantics — the last four under `-race`. Not covered by
design: SIGKILL (R8).

### 5.5 Pause and resume

`GUI.onPause/onResume`: one registry, state changes only, events held while
paused and released after `onResume`, timers suppressed, close while paused
drops held events. Seven scenarios × (evaluator, helper, in-process) plus a
`-race` build: `internal/build/lifecycle_test.go`. Desktop never pauses (one
scenario asserts it). The platform source arrives with the Android driver.

### 5.6 Races

| Test | What runs concurrently |
| --- | --- |
| `cmd/ahdgui` `TestConcurrentWindowsRenderIndependently` (-race) | four Windows rendering with real fonts |
| `TestInProcessGUIAndSQLiteUnderTheRaceDetector` | headless: two Windows, Canvas timer, callbacks committing |
| `TestRealWindowsUnderTheRaceDetector` | real windows: Canvas timer, Window timer committing 10 transactions, background task |
| `TestLifecycleUnderTheRaceDetector` | timers firing while the waiting loop pauses, holds, resumes |
| `TestSQLiteInProcess*` (CI race job) | engine pipes, close, panic |

The keyboard-driven race test that failed in CI (R7) was reproduced locally
by pinning the race build to one busy CPU; the same binary with slower key
pacing finished correctly, so it was input sampling, not a hang.

### 5.7 Test independence

Each test of 15 packages run alone: 1,682 tests, 0 failures. Under
`-shuffle`, three ahdruntime tests failed (also on the `v2.12.0` tag); fixed
in `aef8aca`. `internal/build` passes with `-shuffle=on`. CI's core job runs
four packages with `-shuffle=on`.

## 6. Embedded code integrity

The in-process GUI compiles `cmd/ahdgui`, `cmd/ahdgraphics`, the host and
`cmd/ahdidentity` from a deterministic archive
(`internal/backend/golang/ahdruntime/guivendor/gui.tar.gz`) regenerated by
`tooling/inprocess/sync_gui_archive.py`. `TestGUIArchiveMatchesTheHelpers`
compares every file byte for byte, the file sets by the lists in each
`serve.go`, and versions and go.sum lines with `cmd/ahdgui`. The archive
reader (`vendorarchive.Read`) accepts only regular files with valid relative
names under known prefixes. Workspaces build with `-mod=vendor`,
`GOPROXY=off`.

## 7. CI evidence

| Run | Commit | Result |
| --- | --- | --- |
| 46339936039 | `e51470f` | success (Phase 1 SQLite) |
| 46364156219 | `b78070c` | success (headless GUI) |
| 46434173022 | `23e1cd3` | success, 16 jobs incl. Real windows under Xvfb |
| 46427088123, 46428357841 | `313477b`, `7c0c8ad` | failure; explained in phase-1-window |
| 46462856234 | `4706a26` | success overall; macOS exploratory job failed (stderr messages, §8) |
| 46465948855 | `8b51571` | macOS ARM64 job cancelled by the runner after 15 min (no log); all others success |
| 46468884214, 46470318459 | `69b4c81`, `11346b5` | all required jobs success; macOS exploratory job failed on stderr messages only (§8) |
| 46471734155 | `f6ce7aa` | 17 of 18 jobs success, **including both exploratory real-window jobs (macOS and Windows)**; macOS ARM64 packaging was never started: GitHub reported "The job was not acquired by Runner of type hosted" (macOS arm64 capacity), twice. `f6ce7aa` differs from `11346b5` (that job green) only in one test file and this report. Second re-run of that job: **success**; the run is green |

The Xvfb job uploads its screenshots as the `real-window-screenshots`
artifact.

## 8. macOS and Windows

Natively in CI: the headless helper/in-process matrix, packaging and the
Web suites. Real windows: `TestRealWindowSelfDrivenModesAgree` opens a GUI
Window, a Canvas, and a GUI Window again, each closed by its timer, in both
modes, in the non-blocking job "Real windows, self-driven".

- **Windows (`windows-latest`)**: passes in both modes (runs 46462856234,
  46468884214, 46470318459, 46471734155).
- **macOS (`macos-15`)**: the in-process program's output is exactly the
  helper's in every run, so the main-thread hand-over and the window loop
  hiding and showing again work there. The job failed only because standard
  error carried Core Animation messages, "[CAMetalLayer nextDrawable]
  returning nil because allocation failed". A host trace
  (`AHDCODE_HOST_TRACE=1`) placed them ~260 ms after the loop started, before
  the host showed or hid anything; and run 46470318459 ran the GUI helper
  alone for one window: it printed 45 of the same lines. They are the hosted
  VM's, in both modes; helper mode hides them because the runtime discards a
  helper's standard error. Two host changes made along the way are kept on
  their own merits (`8b51571`: no full-screen clear when nothing is drawn;
  `69b4c81`: the window's first appearance is left to Ebitengine). The test
  now accepts exactly that message on macOS and fails on any other; with
  it the macOS job passed (run 46471734155).
- Keyboard input and screenshot comparison are automated on Linux only.

## 9. Phase 2 prerequisites found

- JDK 21 and Gradle 8.14 are installed; `maven.google.com`, Gradle and Maven
  are reachable. `dl.google.com` (SDK and NDK) was blocked by the session's
  network policy; a personal environment allowing it was created and approved.
- Installing the SDK components requires accepting Google's Android SDK
  License Agreement. That acceptance was not given on the owner's behalf; no
  Android component is installed and no Android artifact or test exists.
- `ahdcode doctor mobile` (`ec51cc0`) reports this machine as: Go 1.26.4 ok,
  JDK 21 ok, Android SDK missing, NDK missing (exit 1). It installs nothing.

## 10. Not verified

Android and iOS (anything). Real in-process windows on macOS and Windows
outside the exploratory CI job. GPU drivers other than Mesa llvmpipe.
