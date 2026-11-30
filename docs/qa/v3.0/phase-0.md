# AhdCode v3.0 — Phase 0: regression baseline

Date: 2026-11-30. Branch `feature/v3.0-mobile`, created from the peeled
`v2.12.0` release commit `4a3d5634309aefb3a3ff8494b36bb3680d2cbbd7`
(annotated tag object `954e5d672d5ccaa96ab128a282cdb9247d2cdf85`), which is
also the current `origin/main`. The tagged CLI reports `AhdCode v2.12.0`.

## Starting point

| Check | Result | Evidence |
| --- | --- | --- |
| `main` HEAD equals the `v2.12.0` tag | yes | `git ls-remote --tags origin` → `v2.12.0^{}` = `4a3d563` |
| GitHub Actions on that commit | success, all jobs | CI run 45085721709 (`main`, push, 21m56s) |
| Prior failed run | one failure on `v2.12-dev` (45075766097), fixed by later runs before the tag | `gh run list` |

CI results above are GitHub's. Everything below this line was run **locally**
in this session unless it says CI.

## Local environment

Linux x86-64 container (kernel 6.18), 4 CPUs, Go 1.26.4 (the version `go.mod`
pins; the system `go` was 1.24.7 and was not used, since AhdCode builds with
`GOTOOLCHAIN=local`), Node 22.23.5. No MySQL or PostgreSQL service, no
display, no Windows or macOS host, no Android SDK/NDK, no Xcode.

## Baseline on the unchanged v2.12.0 tree

| Suite | Command | Result |
| --- | --- | --- |
| Everything except `internal/build` (27 packages, the CI `core` split) | `go list ./... \| grep -v '^ahdcode/internal/build$' \| xargs go test -count=1 -timeout 25m` | all `ok`, exit 0 |
| Native build suite | `go test -count=1 -timeout 60m ./internal/build` | `ok` in 1182 s, exit 0 |

No baseline failures were observed on Linux. Service-backed MySQL and
PostgreSQL integration tests skip without `AHDCODE_TEST_MYSQL_*` /
`AHDCODE_TEST_POSTGRESQL_*`; they run only in CI's service jobs. GUI and
Graphics are covered by their headless scripted-event tests
(`AHDCODE_GUI_HEADLESS_EVENTS`); no real window was opened. Windows and
macOS behavior is covered only by the CI jobs of the tag, not by this
session.

## Required regression: JSON UTF-16 surrogate escapes

**Finding (MAJOR, pre-existing in v2.12.0, both runtimes).** A JSON string
containing an escaped surrogate pair — the standard way to write a
supplementary character in ASCII-only JSON, and the default output of
Python's `json.dumps` — was rejected or corrupted by `JSON.parse` and
`JSON.read`. After reading the high surrogate, `parseUnicodeEscape` advanced
past `\u` and then `parseHex4` skipped one more byte, so the low surrogate's
first hex digit was lost. Identical code in `internal/evaluator/json.go` and
`internal/backend/golang/ahdruntime/ahdruntime.go` meant native and evaluator
agreed with each other while both being wrong, which is why existing parity
tests passed. The documentation already promised surrogate-pair support.

Existing JSON tests used only raw UTF-8 or source-level `\u` escapes, which
the AhdCode lexer decodes before the JSON parser sees them. The new tests
read JSON from files written byte-for-byte so the parser itself is exercised.

Before (v2.12.0, `ahdcode run`, input files hold the literal escapes):

```text
pair JSONError: JSON String has an invalid \u escape
pairTail ok count=5 points= 65533 65533 97 98 99
pairUpper JSONError: JSON String has an invalid \u escape
loneHigh ok count=2 points= 65533 120
loneHighEnd ok count=1 points= 65533
loneLow ok count=1 points= 65533
highHigh JSONError: JSON String has an invalid \u escape
highThenBmp JSONError: JSON String has an invalid \u escape
lowHigh JSONError: JSON String has an invalid \u escape
badHex JSONError: JSON String has an invalid \u escape
short JSONError: JSON String has an incomplete \u escape
badLow JSONError: JSON String has an invalid \u escape
shortLow JSONError: JSON String has an incomplete \u escape
key JSONError: JSON String has an invalid \u escape
"😀"
```

After the fix (`ahdcode run` and `ahdcode build` output byte-identical):

```text
pair ok count=1 points= 128512
pairTail ok count=4 points= 128512 97 98 99
pairUpper ok count=1 points= 119070
loneHigh ok count=2 points= 65533 120
loneHighEnd ok count=1 points= 65533
loneLow ok count=1 points= 65533
highHigh ok count=2 points= 65533 65533
highThenBmp ok count=2 points= 65533 65
lowHigh ok count=2 points= 65533 65533
badHex JSONError: JSON String has an invalid \u escape
short JSONError: JSON String has an incomplete \u escape
badLow JSONError: JSON String has an invalid \u escape
shortLow JSONError: JSON String has an invalid \u escape
key ok count=1 points= 128512
"😀"
```

**Decided behavior** (documented in `docs/JSON.md` / `docs/JSON_TR.md`):

- a high surrogate (`D800`–`DBFF`) immediately followed by an escaped low
  surrogate (`DC00`–`DFFF`) is one supplementary character;
- any other surrogate is unpaired and decodes to U+FFFD, and the escape after
  it is decoded on its own (AhdCode Strings are always valid Unicode; this is
  also what Go's `encoding/json` does, and it keeps every v2.12 input that
  previously decoded successfully decoding to the same text);
- a malformed escape (non-hex digits, fewer than four digits) is a
  `JSONError`, including as the second half of a would-be pair.

Tests added:

| Test | Covers |
| --- | --- |
| `internal/backend/golang/ahdruntime/json_surrogate_test.go` | 16 decode cases, 6 malformed cases, canonical round trip — native runtime |
| `internal/evaluator/json_surrogate_test.go` | the same table — evaluator |
| `internal/build/json_unicode_test.go` | end to end: native build and evaluator print identical code points for 10 files, including `JSON.stringify` of the result |

Both unit tests were confirmed failing on the unfixed code before the fix
(`TestJSONEvaluatorSurrogatePairsDecodeDeterministically/pair` and
`TestJSONSurrogatePairsDecodeDeterministically/pair`).

## Verification after the fix

| Command | Result |
| --- | --- |
| `go test -count=1 ./internal/evaluator ./internal/backend/golang/... ./internal/repl ./internal/lsp ./internal/initweb` | ok (after `tooling/distribution/sync_docs.py` refreshed the starter doc bundle for the `JSON.md` change, which `TestDocumentationBundleMatchesCanonicalDocs` correctly required) |
| `go test -count=1 -run JSON ./internal/build` | ok |
| `go test -race -count=1 -run JSON ./internal/evaluator ./internal/backend/golang/ahdruntime` | ok |
| `go vet ./...`, `gofmt -l .`, `git diff --check` | clean |
| `node --test internal/initweb/pwa_worker_test.cjs` | 4 pass, 0 fail |

The complete suites are re-run on the final Phase 1 tree; see
[phase-1.md](phase-1.md).

## Classification

| ID | Severity | Origin | Status |
| --- | --- | --- | --- |
| P0-1 | MAJOR | v2.12.0 baseline | JSON escaped surrogate pairs rejected/corrupted in both runtimes — fixed and pinned by tests |
| — | BLOCKER | — | none |
| — | regression introduced by this phase | — | none observed |

## Coverage limits

Not verified in this session: Windows and macOS (only the tag's CI), MySQL and
PostgreSQL services, real GUI windows, packaging on a non-Linux host. The
remaining scope areas (compiler, static types, `Local`/`Global`/`uses`,
lambdas, CLI, HTTP/Web/WebSocket/sessions, PWA, private file access,
packaging, security) are covered by the existing suites above, which passed
unchanged; no new tests were written for them in this phase.
