# AhdCode v3.0.0-rc.1 — release candidate

[English] · [Türkçe](RELEASE_3.0.0-rc.1_TR.md)

**Status: release candidate, not yet published.** This page describes the
candidate on the `feature/v3.0-mobile` branch. It becomes a release only
when the owner approves the tag; until then nothing here is published.

## What is new

The same AhdCode programs now run on phones. A program with a GUI Window or
a Graphics Canvas can be packaged as:

- an **Android** application: a debug APK for your own devices, or a
  release APK or App Bundle for Google Play, signed with your key
  (`--release`, `--format aab`);
- an **iOS** application: for the iOS Simulator, or for iPhone and iPad
  signed with your Apple identity and provisioning profile.

On a phone, Windows become screens, a tap is a click, the on-screen keyboard
edits text fields (Turkish letters, emoji, composing keyboards), the
screen stays in the safe area and above the keyboard, `GUI.onPause` and
`GUI.onResume` follow the application going to the background and back,
and files stay in the application's private folder. GUI, Graphics and
SQLite run inside the application; no helper process is started. See
[Mobile](MOBILE.md).

Also in 3.0: `GUI.onPause`/`GUI.onResume` on every platform (a desktop
never pauses), the experimental `--inprocess` build, and the fixes listed
in the [changelog](../CHANGELOG.md).

## Compatibility

- The language does not change; v2.12 programs build and run as before.
- Desktop (Windows, macOS, Linux), Web and PWA builds behave as in v2.12:
  every desktop, Web and database test of v2.12 runs in CI on this
  candidate and passes.
- Mobile builds need tools AhdCode does not ship: Go 1.26+, a JDK 17+, the
  Android SDK and NDK (Android), Xcode on macOS (iOS), and Google's
  bundletool for App Bundles. `ahdcode doctor mobile` checks them.

## Supported targets

| Target | Runs on | Verified |
| --- | --- | --- |
| `android-arm64` | 64-bit ARM phones and tablets, Android 6.0+ | built and inspected in CI; **not run on a phone** |
| `android-x64` | the Android emulator | run in CI (Android 15) |
| `ios-simulator` | the iOS Simulator (arm64, x86_64) | run in CI (iOS 26.2) |
| `ios-arm64` | iPhone and iPad, iOS 15+ | built and linked in CI, unsigned; **not run on a device, not signed with a real identity** |

## Known issues

- **F3 (open):** once, on the CI emulator, a tap on a button right after
  26 keys typed within milliseconds did not reach the application. It has
  not recurred in 42 repetitions of the same sequence with every stage
  measured. Two defects found while investigating it (D12, D13, below)
  are fixed; D13 may also explain F3, but that is not proven.
- **iOS Simulator launch (I4):** once in CI the application wrote nothing
  within 60 s of being launched in the Simulator, while the Simulator's own
  commands took minutes to answer; the next launch in the same Simulator
  worked. It is attributed to the Simulator service, not proven.
- **Not verified on real devices:** nothing has run on an ARM64 Android
  phone or on an iPhone or iPad; iOS signing with a real identity and store
  submission have not been tried. The procedures for doing so are in
  `docs/qa/v3.0/`.
- iOS has no Back gesture: screens are closed by the program.
- Multi-touch gestures and screen readers are not supported on phones.

## Fixed in this candidate (mobile)

- **D7:** letters lost or reordered when keys arrived milliseconds apart.
- **D10:** a word still being composed lost when the application paused.
- **D12:** a key typed right after tapping a text field lost (also in
  release builds).
- **D13:** the whole application drawn 12% darker after key input.

## Security

Release packages are signed with the owner's key, whose passwords AhdCode
reads only from the environment; a debug key, test hooks or trace switches
are refused in a release. Applications request no permission and keep
their data private (Android: no cloud backup, not debuggable in release;
iOS: Application Support, excluded from backups). Details:
[Phase 3 QA report](qa/v3.0/phase-3.md#4-security-and-reliability-review).

## Before the final 3.0.0

The owner's steps (devices, accounts, approval) are listed in the
[RC1 readiness report](qa/v3.0/rc1-readiness.md).
