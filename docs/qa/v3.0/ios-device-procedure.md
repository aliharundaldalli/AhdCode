# AhdCode 3.0 — checking an iOS application on an iPhone or iPad

CI builds iOS applications on macOS and runs them in the iOS Simulator,
driving them through test-only hooks (the Simulator cannot be touched by a
test). Nothing has run on a real iPhone or iPad. This procedure is how the
owner checks one; its results go into
[phase-3.md](phase-3.md) under "iOS device". A step that was not done is
reported as not done, never as passed.

## What you need

- A Mac with Xcode (`ahdcode doctor mobile` shows `Xcode (iOS)` ok) and
  Go 1.26 or later.
- An iPhone or iPad on iOS 15 or later, with Developer Mode on (Settings →
  Privacy & Security), connected by cable or on the same network.
- An Apple Development certificate in the keychain and a development
  provisioning profile that lists the device's UDID (see the
  [release procedure](release-procedure.md)).

## Build and install the test applications

One command, from the repository root on the Mac, with the device connected
and unlocked:

```bash
tooling/ios/prepare_device_checks.sh "Apple Development: Your Name (TEAMID)" ~/profiles/ahdcode-tests.mobileprovision <UDID> dev.example.ahdcode
```

It builds `gui_app`, `keyboard_app`, `sqlite_app` and `canvas_app` for
`ios-arm64`, signed with your identity and profile, as
`dev.example.ahdcode.guiapp`, `….keyboardapp`, `….sqliteapp` and
`….canvasapp` (Apple's bundle identifiers allow no underscores), and
installs them. A wildcard development profile for `dev.example.ahdcode.*`
that lists the device covers all four. `xcrun devicectl list devices`
shows the UDID; `security find-identity -v -p codesigning` shows the
identity.

To see what an application writes while you use it:

```bash
xcrun devicectl device process launch --console --device <UDID> dev.example.ahdcode.keyboardapp
```

## Checks

| # | Application | Do | Expect |
| --- | --- | --- | --- |
| 1 | gui_app | Start it | It fills the screen; nothing is under the status bar, the notch or Dynamic Island, or the home indicator; `started` in the console |
| 2 | gui_app | Tap the cyan field, type `Ayse`, tap Save | The keyboard opens and the screen is laid out above it; `save 1 name=Ayse` |
| 3 | gui_app | Tap Save five times quickly; hold it for two seconds | Five more saves, each once; the held one when you lift the finger |
| 4 | gui_app | Swipe home, come back | `paused 1`, `resumed 1` |
| 5 | gui_app | Tap Details, then Done | `details open`, `details closed` (iOS has no Back gesture: screens close from the program) |
| 6 | keyboard_app | Type `Ayşe Çığ` with the Turkish keyboard, an emoji, and delete once | Each letter as typed; one emoji removed whole; Save writes exactly what is shown |
| 7 | keyboard_app | Type fast with two thumbs; hold the delete key | No letter lost or out of order; exactly the deleted letters gone |
| 8 | keyboard_app | Use a composing keyboard (Japanese Kana, or Chinese Pinyin) without choosing a candidate; tap the yellow field; tap Save | The composed text stays in the cyan field (`save N name=...`); the keyboard stays open between fields |
| 9 | keyboard_app | With the keyboard open, swipe home | `paused N name=...` holds everything typed, including a word still being composed |
| 10 | keyboard_app | Rotate the device | The screen is laid out again; the text is kept |
| 11 | keyboard_app | On an iPad, close the keyboard with its keyboard key | The field loses the focus; the screen stays |
| 12 | sqlite_app | Tap Add twice; swipe the application away in the app switcher; start it again | `rows 2` |
| 13 | canvas_app | Tap the Canvas's corners and center | The reported coordinates match the Canvas, not the screen |
| 14 | any | Files app → On My iPhone | No AhdCode test application appears (its data is private) |

If a check fails, collect the device's state before touching it again:

```bash
tooling/ios/collect_device_report.sh <UDID> 15 ios-report
```

It saves the device's details, its system log for the last 15 minutes
(the application's output and UIKit's messages; open it with Console.app),
crash reports (including watchdog terminations) and the display details.

Record the device model, iOS version, the console lines and screenshots.
A failure is reported with what happened; tests and expectations are not
changed to pass.
