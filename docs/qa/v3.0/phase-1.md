# AhdCode v3.0 — Phase 1: in-process runtime, SQLite slice

Date: 2026-11-30. Branch `feature/v3.0-mobile`. Design and scope:
[v3.0 mobile architecture](../../plans/v3.0-mobile-architecture.md).

## What changed

| Area | Change | Compatibility |
| --- | --- | --- |
| `internal/sqliteengine` | The ahdsqlite engine, moved unchanged (`git mv` of `main.go` and its tests); exports `Serve(io.Reader, io.Writer)` | `ahdsqlite` behaves and speaks the protocol exactly as before |
| `cmd/ahdsqlite` | Thin `main` around `sqliteengine.Serve` | same usage message, same exit code |
| Runtime client (`ahdruntime/sqlite.go`) | Uses `ahdSQLiteInProcess` over `io.Pipe` when set; closes the engine at exit (bounded 10 s wait); an engine panic becomes the usual permanent failure | helper path unchanged; helper error texts unchanged |
| `sqlitevendor` | Pinned engine graph (go-sqlite3 0.35.4, wasm 5.0.35304, julianday 1.0.0, x/sys 0.47.0) as a deterministic 2.1 MB `vendor.tar.gz`; validated extraction | new embedded data only |
| `internal/build` | `Options{InProcess}`, `BuildProgramWith`, `ConfigureInProcess`; sub-package workspace files (name validated with `fs.ValidPath`) | `BuildProgram` unchanged |
| CLI | `ahdcode build --inprocess`, `ahdcode package --inprocess` (not with `--web`) | additive |
| Diagnostics | `BCK008`: `--inprocess` with GUI, Graphics, Plot, Numeric, or Latex/PDF | new code |
| Docs | CLI, Packaging (EN/TR), SQLite third-party notice, starter doc bundle | — |
| CI | push trigger for `feature/v3.0-mobile` | — |

## Tests added

| Test | Proves |
| --- | --- |
| `TestSQLiteHelperAndInProcessModesAgree` | value kinds, Unicode, transactions, five error cases, closed handle, WAL file, backup, read-only reopen: byte-identical output in both modes |
| `TestSQLiteAcceptanceProgramInBothModes` | the frozen v0.3.0 acceptance program and its clean second-run `SQLiteError`, in both modes |
| `TestSQLiteInProcessClosesConnectionsAtExit` | an open transaction at exit is rolled back and no `-journal` remains |
| `TestSQLiteHelperModeNeedsTheHelper` | the same missing-helper setup really breaks helper mode, so the in-process passes are meaningful |
| `TestInProcessRejectsHelperOnlyModules` | `BCK008` names GUI and Graphics |
| `TestInProcessLeavesPlainProgramsAlone` | no engine or vendor tree for programs without SQLite |
| `TestInProcessSQLiteWorkspaceCompilesForMobileTargets` | full `android/arm64` link; every `ios/arm64` package except `main`/`runtime/cgo` compiled; `darwin/arm64` link of `main` |
| `TestEmbeddedVendorTreesAreConsistentAndDisjoint`, `TestAllVendorTreesComposeAndBuildOffline` (extended), `TestSQLiteVendorMatchesTheMainModule` | the SQLite tree is disjoint from the others, builds offline with an empty module cache, and pins go.mod's versions |
| `TestInProcessPackageHoldsNoSQLiteHelper`, `TestInProcessPackageRejectsGUI` | the package contains no `ahdsqlite`, runs twice with `PATH=` and a bogus helper path, and GUI is refused |

## Results

Local (Linux x86-64, Go 1.26.4), on the final tree `e51470f`:

| Command | Result |
| --- | --- |
| `go list ./... \| grep -v '^ahdcode/internal/build$' \| xargs go test -count=1 -timeout 25m` | all ok, exit 0 |
| `go test -count=1 -timeout 60m ./internal/build` | ok (1072 s), exit 0 |
| `go test -race -count=1 ./internal/backend/golang/ahdruntime/ ./internal/evaluator/ ./internal/sqliteengine/` | ok, exit 0 |
| `go vet ./...`, `gofmt -l .`, `git diff --check`, `tooling/distribution/sync_docs.py` | clean |

GitHub Actions (CI, not local), run 46339936039 on `e51470f`: **success**
for every job: Core tests and static checks, Native build suite, macOS
ARM64 verification and packaging, Windows x64 verification and packaging,
Native Linux ARM64 and macOS x64 acceptance, nested helper modules (ahdgui,
ahdgraphics, ahdidentity, ahdplotview), targeted race, MySQL 8.4, and
PostgreSQL 17 and 18.

Compared with the Phase 0 baseline, nothing that passed before fails now.

## Measurements (one sample each, indicative only)

| | Helper mode | `--inprocess` |
| --- | --- | --- |
| Executable for a small SQLite program | 7.0 MB + `ahdsqlite` 14.9 MB | 18.2 MB, nothing else |
| `ahdcode build`, empty Go build cache | 14.3 s | 29.5 s |
| `ahdcode` binary | 50.2 MB | 52.4 MB (+2.2 MB: archive and engine source) |

## Classification

| ID | Severity | Item |
| --- | --- | --- |
| — | BLOCKER | none |
| P1-1 | MINOR | `--inprocess` needs Go 1.26 or later (the engine's `go` directive); documented |
| P1-2 | MINOR | exits that bypass `AhdMain` skip the engine close. SQLite rolls back at next open, as after a helper crash |
| P1-3 | MINOR | the in-process engine is not run under `-race` inside a generated program; the engine package and runtime are race-tested on their own |

## Not verified

No Android or iOS device, emulator, SDK, NDK, or Xcode was available. The
mobile check covers compilation only. iOS final compile and link need Xcode
and were **not** done. `HTTP.persistentSessions` uses the same client and
was not exercised separately in in-process mode. Windows and macOS results
above are CI's, not local.
