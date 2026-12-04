# AhdCode v3.0.0-rc.1 — release-candidate readiness

Date: 2026-12-03. Branch `feature/v3.0-mobile`. Release notes:
[English](../../RELEASE_3.0.0-rc.1.md), [Türkçe](../../RELEASE_3.0.0-rc.1_TR.md).
Phase reports: [Phase 2](phase-2.md), [Phase 3](phase-3.md).

**Summary.** Every platform's build, packaging and automated run is verified
in CI on the candidate (§1). The technical preparation for RC1 is done:
version `3.0.0-rc.1`, release notes, changelog, procedures and tools for
real devices. What remains needs the owner: runs on real devices, signing
with real identities, and the approvals for merge, tag and release (§5).
Two findings stay open and are named in the release notes (§3).

Nothing has been merged to `main`, tagged, released or submitted to a
store.

## 1. Verification by platform

"Build" is compiling and packaging; "run" is executing the result
automatically; "device" is a person's real hardware.

| Platform | Build / package | Run (automated) | Real device | Evidence |
| --- | --- | --- | --- | --- |
| Linux x64 | native CLI, helpers, distribution archives | full test suite, Web/PWA, real windows under Xvfb (helper and in-process) | CI runners only | `core`, `native-build`, `real-windows` jobs |
| Linux ARM64 | native CLI and helpers | native compiler, editor and application regressions | CI runner only | `Native Linux ARM64 acceptance` |
| macOS ARM64 | CLI, helpers, tar.gz, pkg, dmg (unsigned) | Web, HTTPS, PWA, deployment, race tests, in-process matrix, real windows | CI runner only | `macOS ARM64 verification and packaging`, `Real windows, self-driven (macos-15)` |
| macOS x64 | native CLI and helpers | native regressions | CI runner only | `Native macOS x64 acceptance` |
| Windows x64 | CLI, helpers, x64 installer | Web, HTTPS, PWA, packaging, migrations, race tests, in-process matrix, real windows | CI runner only | `Windows x64 verification and packaging`, `Real windows, self-driven (windows-latest)` |
| Web / PWA | Web packages, PWA worker | HTTP, HTTPS, PWA worker, deployment | browsers in CI | `core` (`Test PWA worker`), the Web jobs above |
| Databases | — | SQLite (all jobs), MySQL 8.4, PostgreSQL 17/18 | — | database jobs |
| Android arm64 | debug APK, release APK, App Bundle (inspected: ELF, 16 KiB alignment, signatures, manifest) | none: hosted runners cannot run an ARM64 emulator | **not run** | `TestAndroidAPKContents`, `TestAndroidReleaseAPK`, `TestAndroidAppBundle` |
| Android x64 (emulator) | debug and release APKs | GUI, Canvas, keyboard, SQLite, release, F3 and D12 reproductions, 3 repetitions each | n/a | `Android (APK build and emulator)` |
| iOS Simulator | .app (arm64 + x86_64, ad hoc) | keyboard, lifecycle, SQLite in iOS 26.2 | n/a | `iOS` workflow |
| iOS arm64 | .ipa, unsigned (no Apple identity in CI) | none | **not run, not signed** | `TestIOSDeviceLink` |

`ahdcode run` and `ahdcode build` both compile natively; where they differ
is where the GUI, Graphics and SQLite engines run (helper processes on the
desktop, in-process on phones). The agreement tests cover both:
`TestGUIHelperAndInProcessModesAgree`, `TestGraphicsHelperAndInProcessModesAgree`,
`TestSQLiteHelperAndInProcessModesAgree`, `TestInProcessKeepsSeveralWindowsIndependent`,
`TestRunAndBuildAcceptUnicodePathsWithSpaces`.

CI evidence on the code of this candidate: runs 47184291522 and 47191631961
(all 20 jobs pass), iOS runs 47184291457 and 47191631963; on the candidate
itself (version `3.0.0-rc.1`), run 47216045838 (all 20 jobs pass), §6.

## 2. Security and data integrity

| Area | State |
| --- | --- |
| Signing secrets | never in the repository or on a command line; release refuses the debug key, test hooks and trace switches ([Phase 3 §4](phase-3.md#4-security-and-reliability-review)) |
| Release contents | no test hooks, no trace switch, no Android log calls (tested); Android release not debuggable |
| Permissions and privacy | none requested; data in private folders, out of backups |
| Text input integrity | D7, D10, D12 fixed with exact-text regression tests on Android and iOS |
| Data at pause | the pause handler sees all text, including text being composed (D10) |
| Bundle identifiers (iOS) | Apple's rule enforced (letters, digits, hyphens, periods); the default derived from the name no longer contains underscores, which a device or the App Store would refuse — found and fixed in this round |
| Device tests on a person's phone | rotation and keyboard settings restored afterwards — found and fixed in this round |

## 3. Open findings

| ID | Finding | State |
| --- | --- | --- |
| F3 | A tap lost once after 26 keys within milliseconds (CI emulator) | open; not reproduced in 42 measured repetitions; D13 may explain it, not proven ([Phase 3 §4.1](phase-3.md#41-f3-investigation-stabilization-round-2026-12-03)) |
| F4 | One desktop screenshot under Xvfb failed with only "exit status 1" (helper mode, run 47230356337) | open; cause not known, not reproduced in 5 local runs; the report now names the command and its error ([Phase 3 §4.3](phase-3.md#43-finding-f4-one-desktop-screenshot-failure-under-xvfb)) |
| I4 | One iOS Simulator launch without output for 60 s, with `simctl` itself taking minutes | open; attributed to the Simulator service, not proven; measured further on recurrence ([Phase 3 §4.2](phase-3.md#42-ios-one-launch-without-output)) |

## 4. Real devices: what to run

Android (one command, ARM64 phone over USB):

```bash
tooling/android/run_device_tests.sh
```

iOS (Mac with Xcode, device connected; then the hand checks of the
procedure):

```bash
tooling/ios/prepare_device_checks.sh "Apple Development: Your Name (TEAMID)" ~/profiles/ahdcode-tests.mobileprovision <UDID> dev.example.ahdcode
```

Procedures: [Android](android-device-procedure.md), [iOS](ios-device-procedure.md).
Failure reports: `tooling/android/collect_device_report.sh`,
`tooling/ios/collect_device_report.sh`. None of these has been run on a
real device yet.

## 5. What only the owner can do

1. Run §4 on an ARM64 Android phone and on an iPhone or iPad; send the
   results folders.
2. Decide on F3 and I4 for RC1: release with them as known issues (as the
   release notes now state), or wait.
3. Approve, explicitly: merging `feature/v3.0-mobile` into `main`, the tag
   `v3.0.0-rc.1`, and a GitHub pre-release.
4. For store builds later (not needed for RC1): the Android upload key and
   Play Console; the Apple Distribution identity, App Store profile and App
   Store Connect ([release procedure](release-procedure.md)).

## 6. CI on the version change

| Run | Commit | Result |
| --- | --- | --- |
| CI 47209460619 | `71437e8` (version `3.0.0-rc.1`) | 5 jobs failed, all at the CI's release gates, which still expected `AhdCode v2.12.0` and 2.12.0 file names; the artifacts themselves were built (Linux archives `AhdCode-3.0.0-rc.1-linux-{amd64,arm64}.tar.gz` built, leak-checked, verified). iOS 47209460633 passed. |
| CI 47216045838 | `ff7814c` (gates pinned to `3.0.0-rc.1`) | **all 20 jobs pass**: Linux archives installed and run, macOS arm64 tar.gz/pkg/dmg built and the pkg installed (`versions/3.0.0-rc.1`), Windows x64 installer built and installed, native acceptance on Linux ARM64 and macOS x64, Web/PWA, databases, real windows, Android (APK, release APK, App Bundle, every device test 3/3) |
| iOS 47216045876 | `ff7814c` | first attempt cancelled without a runner (I1); re-run (attempt 2): **all steps pass** — Simulator contents, device link, package rules, keyboard and SQLite in the Simulator |

Artifacts built by run 47216045838 (CI artifacts only, unsigned, not
published):

| File | SHA-256 |
| --- | --- |
| `AhdCode-3.0.0-rc.1-linux-amd64.tar.gz` | `b37c72a1308e70632fcfe0f60fd2b08b5f4aa97c092b0b035b4c8e5045c8897c` |
| `AhdCode-3.0.0-rc.1-linux-arm64.tar.gz` | `ad1f16c9e0f170324fe6d7ff3ff782e804d33bdb5bb151b6401684bef87f0b26` |
| `AhdCode-3.0.0-rc.1-macos-arm64-unsigned.dmg` | `d567ffc4153c1024c4e6e6e07536c726437c104cf9985cafca5eaae582080385` |
| `AhdCode-3.0.0-rc.1-macos-arm64-unsigned.pkg` | `8db13ff55c1dde8ec1a0c9ec88af32dbb68b7efff8ad7c88403340a89a0f032b` |
| `AhdCode-3.0.0-rc.1-macos-arm64-unsigned.tar.gz` | `69a6f6b17cf0bf6f1dec4a56ba9e60bc5af72dc4debe12f1ded7985606078b2c` |
| `AhdCode-3.0.0-rc.1-macos-x64-unsigned.dmg` | `f68d777313362985bbdeed1d05b633ed65834b3bf348df0e51e3f95e05f38184` |
| `AhdCode-3.0.0-rc.1-macos-x64-unsigned.pkg` | `245083097fe62f04127de702b312ef6e3e9eddbbd26808726c7252aa9d56d08d` |
| `AhdCode-3.0.0-rc.1-macos-x64-unsigned.tar.gz` | `9f56f3092853e51401c423e7410fd20b2a522e329b257d2fa494192838456d12` |
| `AhdCode-3.0.0-rc.1-windows-x64.exe` | `4cd40691991adb7866378e2a409610f3a9ec7b4ecf2f1e8b8219b52393d367fb` |

The gates stay literal values (`AhdCode v3.0.0-rc.1`, `AhdCode-3.0.0-rc.1-…`)
rather than being read from the source, so a release cannot change its
identity without the CI saying so.
