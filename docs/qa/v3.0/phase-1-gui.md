# AhdCode v3.0 — Phase 1 (continued): GUI engine, headless in-process GUI, QA follow-ups

Date: 2026-11-30. Branch `feature/v3.0-mobile`. Decision record:
[v3.0 GUI engine decision](../../plans/v3.0-gui-engine-decision.md).

## Commits

| SHA | Content |
| --- | --- |
| `b69fb36` | In-process SQLite hardening: signal close, Go 1.26 diagnostic, connection-state fix, `-race` tests, independent expected output |
| `4a69804` | `ahdgui`: driver/core boundary, engine-free key names, per-Window font faces |
| `b78070c` | Headless in-process GUI prototype, GUI core archive, shared-module vendor composition |
| `29ae3ae` | GUI engine decision record, CHANGELOG |

## Findings and fixes

| ID | Severity | Origin | Finding | Status |
| --- | --- | --- | --- | --- |
| G-1 | **BLOCKER for in-process GUI** | v2.12 design, harmless with one Window per process | All Windows shared x/image font faces, which are not safe for concurrent use. With several Windows in one process a `-race` test reproduced a data race in `sfnt.LoadGlyph` | fixed in `4a69804`: each model owns its faces; the parsed font (read-only) is still shared |
| Q-1 | MAJOR | introduced in Phase 1 (`e51470f`), masked by test order | The new `started` flag survived the test fixture that releases a SQLite helper; `go test -run TestSQLite ./internal/backend/golang/ahdruntime` panicked with a nil encoder. The full package run passed only because an earlier test reset the session wholesale | fixed in `b69fb36`: "connected" is derived from the encoder, as before Phase 1 |
| Q-2 | MINOR | Phase 1 | SIGTERM (`ahdcode stop`) or Ctrl+C ended an in-process program without closing the engine; the helper mode closes connections when its input ends. Integrity was preserved by SQLite's journal recovery, but the modes differed. A first fix exposed a race: the program could raise `SQLiteError` and exit 1 before the signal was re-raised | fixed in `b69fb36`: close the engine, block further SQLite calls, re-raise the same signal (exit status unchanged: 143 / SIGTERM); tested 3× in a row |
| Q-3 | MINOR | Phase 1 | Go 1.25 failed inside `go build` with a hint calling it a code-generation defect (reproduced with a real Go 1.25.5) | fixed: `BCK006` names the requirement before building |
| Q-4 | MINOR | Phase 1 | Mode-parity test compared the modes with each other and with substrings only | fixed: pinned to SQLite's own full expected output, verified line by line |

## Prototype evidence

- **Engine comparison** (scratch prototypes presenting an RGBA frame, Go
  1.26.4): Ebitengine builds for linux/windows/darwin with `CGO_ENABLED=0`
  (8.0–8.7 MB); Fyne 2.8.3 builds for none of them without cgo and fails on
  Linux even with gcc for lack of GL headers; Gio 0.10.3 builds only for
  Windows without cgo (6.6 MB). No candidate compiles for Android without
  cgo/NDK.
- **Headless in-process GUI:** a GUI + SQLite program built with
  `InProcessHeadlessGUI`, run under `strace -f -e trace=execve` with both helper
  paths pointing at nonexistent files, made exactly one `execve` (itself) and
  printed `saved 1: çay`.
- **Rendering cost** (one sample, x86-64): full redraw of a 360×800 logical
  window, 50 widgets: 2.6 ms at scale 1; 8.8 ms and 10 MB allocated at scale 3
  (1080×2400).

## Tests added

| Test | Proves |
| --- | --- |
| `TestGUIHelperAndInProcessModesAgree` (8 subtests) | form, text editing, styles, widgets + scripted dialogs: each prints its independent expected output in helper and in-process mode |
| `TestInProcessGUIKeepsSeveralWindows` | two Windows stay independent sessions in both modes |
| `TestInProcessGUIRefusesARealWindow` | without a window driver, `GUI.window` raises GUIError naming the reason; nothing is printed as if it opened |
| `TestInProcessGUIAndSQLiteUnderTheRaceDetector` | the generated program built with `-race`: two Windows, a timer, GUI callbacks committing transactions to in-process SQLite — no race, correct result |
| `TestGUICoreArchiveMatchesTheHelper` | the embedded core is byte-identical to `cmd/ahdgui`'s core files, the file set follows the driver list in `serve.go`, and versions/go.sum lines match `cmd/ahdgui` |
| `TestMergeVendorModuleSections`, extended `TestAllVendorTreesComposeAndBuildOffline` | shared modules (x/text, x/sys) merge; two versions are refused; all seven trees build offline together |
| `cmd/ahdgui`: `TestConcurrentWindowsRenderIndependently`, `TestConcurrentSessionsShareNoTextState`, `TestKeyNamesMatchTheDriver` | G-1 regression under `-race`; the core and driver key sets stay identical |
| `ahdruntime`: `TestSQLiteInProcess*` (4) | concurrent calls, exit close during calls, engine panic, rollback — under `-race` in CI's targeted race job |
| `TestSQLiteInProcessClosesConnectionsOnSIGTERM` (Unix) | Q-2 |
| `TestInProcessExplainsAnOldGoToolchain`, `TestGoMinorVersionParsing` | Q-3 |

## Regression results

Local (Linux x86-64, Go 1.26.4) on `b78070c`:

| Suite | Result |
| --- | --- |
| all packages except `internal/build` | ok, exit 0 |
| `go test -count=1 ./internal/build` | ok, exit 0 |
| `go test -race` for `ahdruntime`, `evaluator`, `sqliteengine` | ok, exit 0 |
| `go vet` and `go test -race` in `cmd/ahdgui`, `cmd/ahdgraphics`, `cmd/ahdplotview`, `cmd/ahdidentity` | ok, exit 0 |
| `go vet` for `cmd/ahdgui` with `GOOS=windows` and `GOOS=darwin` | clean |

GitHub Actions (CI, not local) run 46364156219 on `b78070c`: **success** for
every job — core and static checks (including the PWA worker test and the
Linux distribution build), native build suite, macOS ARM64 and Windows x64
verification and packaging, Linux ARM64 and macOS x64 acceptance, all four
nested helper modules under `-race`, targeted race, MySQL 8.4, PostgreSQL 17
and 18. Web, HTTP, WebSocket, session and PWA suites are part of these and
show no regression.

Nothing that passed at the Phase 0 baseline fails now. The previously
reported JSON surrogate tests still pass; they assert fixed expected values
(not only native/evaluator agreement).

## Remaining issues

| Severity | Item |
| --- | --- |
| BLOCKER for Android/iOS | no window driver for in-process GUI yet (desktop main-thread driver, then `ebiten/v2/mobile` screen-stack driver); no Android SDK/NDK or Xcode in this environment |
| MAJOR | Graphics (`ahdgraphics`) not split yet; `--inprocess` still rejects it with `BCK008` |
| MAJOR | Main-thread hand-over in generated `main` is unimplemented; it changes the runtime start-up sequence and needs its own full GUI regression run |
| MINOR | Full-frame software rendering at phone resolution allocates ~10 MB per redraw (measured); needs buffer reuse before scrolling on phones |
| MINOR | Exits that bypass `AhdMain` and are not SIGINT/SIGTERM (an uncaught panic on another goroutine, SIGKILL) skip the engine close; SQLite rolls back at next open, as after a helper crash |
| MINOR | Self-drawn widgets have no screen-reader support on any platform (U11) |

## Not verified

No Android or iOS build, emulator, or device. No real desktop window was
opened in-process (no driver exists). Windows and macOS results are CI's.
