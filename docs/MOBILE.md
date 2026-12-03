# Mobile (Android and iOS) — v3.0 development

[English] · [Türkçe](MOBILE_TR.md)

[Back to README](../README.md) · [CLI](CLI.md) · [GUI](GUI.md) · [Packaging](PACKAGING.md)

**Status: in development on the `feature/v3.0-mobile` branch.** An AhdCode
program with a GUI Window or a Graphics Canvas can be packaged as an Android
APK or App Bundle, debug or release; CI runs it on an x86_64 emulator. iOS
applications are built on macOS for the iOS Simulator and for iPhone and
iPad (see [iOS](#ios)). What is and is not verified is listed at the end of
this page and in the [Phase 3 QA report](qa/v3.0/phase-3.md); read them
before relying on a phone build.

## What you need

Android builds need tools that AhdCode does not ship and does not install:

- Go 1.26 or later (the same Go AhdCode builds with),
- a JDK 17 or later (`javac`, `keytool`),
- the Android SDK with `platform-tools`, a platform (such as
  `platforms;android-35`) and `build-tools` (such as `build-tools;35.0.0`),
- the Android NDK (such as `ndk;28.2.13676358`).

The Android SDK and NDK are Google's, under the
[Android Software Development Kit License Agreement](https://developer.android.com/studio/terms).
Installing them means accepting that agreement; that decision is yours.
`tooling/android/install_sdk.sh <folder>` installs exactly the packages above
and stops if any of them would need a license other than
`android-sdk-license`. Set `ANDROID_HOME` to the SDK folder, then check:

```bash
ahdcode doctor mobile
```

The first Android build also fetches Ebitengine's binding tool
(`ebitenmobile`, Ebitengine v2.10.2) and its gomobile through the Go module
proxy, verified by Go's checksum database. Desktop builds stay offline.

## Packaging

```bash
ahdcode package notes.ahd --target android-arm64
```

writes `dist/notes.apk` for 64-bit ARM phones. `--target android-x64` builds
for the x86_64 emulator, and `--target android-arm64,android-x64` puts both
in one APK; the device picks its own.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--name` | the entry file's name | the launcher label and the APK's file name |
| `--app-id` | `dev.ahdcode.app.<name>` | the application id; it must stay the same across updates |
| `--version-code` | 1 | the whole-number version Android compares on update |
| `--version-name` | `1.0` | the version shown to people |
| `--icon` | the AhdCode icon | a PNG launcher icon |
| `--output` / `-o` | `dist` | the output folder |

### Debug and release packages

Without `--release` the package is a **debug** package: debuggable, signed
with the Android debug key (`~/.android/debug.keystore`, created with
`keytool` if missing, as the Android tools do), for testing on your own
devices. It cannot be published to a store.

With `--release` it is a **release** package, for Google Play or your own
distribution:

```bash
export AHDCODE_ANDROID_KEYSTORE_PASSWORD='...'   # read from the environment only
ahdcode package notes.ahd --target android-arm64 --release \
  --keystore ~/keys/notes-upload.p12 --key-alias upload --version-code 3 --version-name 1.2
```

| | Debug | Release |
| --- | --- | --- |
| Signed with | the Android debug key | your key (`--keystore`, `--key-alias`) |
| `android:debuggable` | `true` | `false` (adb cannot read its files with `run-as`) |
| Test hooks, trace switch | in test builds only | never; a release is refused with them |
| Formats | APK | APK, or App Bundle with `--format aab` |

Signing rules:

- The keystore password is read from `AHDCODE_ANDROID_KEYSTORE_PASSWORD`, the
  key password from `AHDCODE_ANDROID_KEY_PASSWORD` (it defaults to the
  keystore password). Passwords are never command-line arguments, of
  AhdCode or of the signing tools, so they do not appear in shell history or
  process lists.
- A release is refused without a keystore, alias or password, with the
  Android debug key or alias, and after signing if the certificate turns
  out to be an Android debug certificate (the output is then removed).
- Keep the keystore outside the project folder and out of version control
  (AhdCode's own `.gitignore` ignores `*.keystore`, `*.jks`, `*.p12` and
  `*.mobileprovision`; add the same to your project's), and back it up: an
  application can only be updated with the key it was first published
  with. With Google Play App Signing, Google keeps the app signing key and
  the key you hold is the upload key.

A key can be made with the JDK's `keytool`:

```bash
keytool -genkeypair -keystore ~/keys/notes-upload.p12 -storetype PKCS12 -alias upload \
  -keyalg RSA -keysize 3072 -validity 10000 -storepass:env AHDCODE_ANDROID_KEYSTORE_PASSWORD \
  -dname "CN=Your Name, O=Your Organization"
```

### App Bundles

Google Play takes Android App Bundles. `--release --format aab` writes
`dist/notes.aab`. It needs Google's bundletool, which is not part of the
Android SDK and which AhdCode neither ships nor downloads: download
`bundletool-all-<version>.jar` from Google's bundletool releases on GitHub
(AhdCode's CI uses 1.18.3) and set `AHDCODE_BUNDLETOOL` to its path. The
bundle is signed with your upload key by the JDK's `jarsigner`, verified, and
validated by bundletool; native libraries are stored uncompressed and
aligned to 16 KiB pages in the APKs Google Play generates from it.

### Supported architectures and Android versions

| Target | ABI | Runs on |
| --- | --- | --- |
| `android-arm64` | `arm64-v8a` | 64-bit ARM phones and tablets: practically every Android device sold since 2017 |
| `android-x64` | `x86_64` | the Android emulator on x86-64 computers, x86-64 Chromebooks |

32-bit ARM (`armeabi-v7a`) and 32-bit x86 are not built. The minimum Android
version is 6.0 (API 23); the target SDK is the newest platform installed
(API 35 in CI), as Google Play requires.

The APK contains the program, its runtime, AhdCode's GUI, and Ebitengine,
compiled into one native library per ABI, plus a small activity. It contains
nothing of the Android SDK or NDK, requests no permission, and opts out of
Android's cloud backup (`allowBackup="false"`).

## iOS

iOS applications are built on a Mac with Xcode (`ahdcode doctor mobile`
reports it); AhdCode generates no Xcode project. The same program builds
for both systems.

```bash
ahdcode package notes.ahd --target ios-simulator
```

writes `dist/notes.app` for the iOS Simulator on this Mac (arm64 and
x86_64), signed ad hoc; install it with `xcrun simctl install booted
dist/notes.app`.

```bash
ahdcode package notes.ahd --target ios-arm64 --app-id dev.example.notes \
  --sign-identity "Apple Development: Your Name (TEAMID)" \
  --provisioning-profile ~/profiles/notes.mobileprovision
```

writes `dist/notes.ipa` for iPhone and iPad (arm64, iOS 15 or later), signed
with the identity in your keychain and the entitlements of the provisioning
profile; add `--release` with an Apple Distribution identity and an App
Store profile for the App Store (see the
[release procedure](qa/v3.0/release-procedure.md)). A device build without
an identity and a profile is refused: an unsigned application cannot be
installed. `--name`, `--app-id` (the bundle identifier: letters, digits, hyphens and periods, as Apple requires; the default turns spaces into hyphens), `--version-code`
(`CFBundleVersion`), `--version-name` and `--icon` mean what they mean for
Android; the icon is scaled to 1024 pixels and made opaque, as iOS requires.

The application contains the program compiled for iOS (Ebitengine's
binding tool makes it an xcframework), a small Objective-C shell AhdCode
generates, and its compiled icon; it links only iOS system libraries, asks
for no permission, and keeps its files in its private Application Support
folder, out of device backups. A release has no trace switch and no test
hooks.

How the iOS shell behaves:

- **Touch** reaches the window loop's queue, in order, as on Android.
- **Keyboard.** A focused text field is edited through an invisible
  UITextField (one-line fields, passwords) or UITextView (TextArea), the
  same single-source-of-truth design as on Android; composing text
  (Japanese, Chinese) is part of the text and underlined. A password field
  keeps its text when typed into again (iOS would clear it). Return in a
  one-line field is Enter.
- **Safe area.** The screen stays inside the safe area (status bar, notch
  or Dynamic Island, home indicator) and above the keyboard.
- **Pause and resume** follow the application becoming inactive and active
  again; iOS gives the pause handler a few seconds in the background.
- **No Back gesture.** iOS has none: screens are closed by the program.

## How a program behaves on a phone

The language does not change. The same program builds for the desktop and
for Android.

- **Windows are screens.** Every open Window, dialog or Canvas is a screen;
  the most recently opened one is shown and receives input, the others stay
  open beneath it with their state. Closing the top one (from the program,
  or with the system Back gesture) reveals the one beneath. Back on the last
  screen closes it like closing a desktop window; when the program then
  ends, the application ends.
- **Size.** A Window fills the screen; its `width` and `height` are only a
  hint. A Canvas keeps its size and proportions and is scaled to fit.
- **Safe area.** Nothing is drawn under the status bar, the navigation bar,
  a display cutout or the on-screen keyboard.
- **Touch.** A tap is a click, dragging a finger is a drag, and there is no
  hover. Only the first finger counts. Every touch is delivered in order, so
  no tap is lost however quick, and a long press lasts as long as the finger
  stays down; a Button clicks when the finger lifts.
- **Keyboard.** Tapping a TextInput, PasswordInput or TextArea opens the
  phone's on-screen keyboard and the screen is laid out above it. While the
  field has the focus, its text is held by an invisible Android text field,
  which the keyboard edits as it edits any Android text field; after every
  change the field shows exactly what that text field holds. Typing,
  deleting, the keyboard's corrections and composing text (part of the text,
  underlined while the keyboard composes it) all reach the field, in order, however
  fast keys arrive. Text the keyboard is still composing is kept when the
  focus moves. Closing the keyboard (Back) takes the focus from the field and
  does not close the screen. A hardware keyboard types as well. A TextArea
  shows composing text without the underline. A PasswordInput tells
  the keyboard that it holds a password, so the keyboard does not learn or
  suggest from it. If the program sets a field's text while it is being
  edited, the program's text wins, as on a desktop.
- **Pause and resume.** `GUI.onPause` and `GUI.onResume` run when the
  application goes to the background and comes back (see
  [GUI](GUI.md#application-pause-and-resume)). Save or commit in the pause
  handler: Android may end a paused application without notice, and it then
  starts from the beginning.
- **Files.** The working folder is the application's private files folder,
  so `SQLite.open("notes.db")` keeps the database there; temporary files go to
  its cache folder. Other applications cannot read them.
- **Output.** `write` goes to the device log under the tag `GoLog`
  (`adb logcat -s GoLog`).
- **Modules.** Only modules that run inside the program are available:
  GUI, Graphics, SQLite and everything without a helper. A program that uses
  Plot, Numeric's helper-backed operations, or Latex/PDF is refused when it is
  packaged.

## What the tests check

Each check below is a test that runs in CI on every commit of the branch;
which commit passed which test is recorded in
[the Phase 2 QA report](qa/v3.0/phase-2.md).

| Check | Test |
| --- | --- |
| The APK holds an AArch64 and an x86-64 library, each needing only Android system libraries, aligned for 16 KiB pages, stored uncompressed and page-aligned; manifest, signature and alignment verify | `TestAndroidAPKContents` |
| A GUI program starts, taps reach the right controls inside the safe area, quick taps in a row and a long press click the right number of times, Home and return pause and resume once each, Back closes a second screen and then the program, and the application ends | `TestAndroidDeviceGUI` (x86_64 emulator, Android 15) |
| A Canvas keeps its proportions; taps report Canvas coordinates, also five in a row and after coming back from the background | `TestAndroidDeviceCanvas` |
| The on-screen keyboard opens and the screen is laid out above it; typing, deleting, Turkish letters, emoji, composing text; composing text kept when the focus moves to another field; Back closes the keyboard only; text kept across rotation and the background; 26 letters typed and 28 deleted a few milliseconds apart, none lost or out of order | `TestAndroidDeviceKeyboard` |
| Rows committed to SQLite survive the process being killed | `TestAndroidDeviceSQLite` |

## Not verified yet

- No run on an ARM64 phone or ARM64 emulator: the ARM64 library is checked
  by inspection only. Hosted CI runners cannot run an ARM64 emulator (see the
  QA report); [the phone procedure](qa/v3.0/android-device-procedure.md) runs
  the same tests on a real phone.
- No run on Android versions other than the CI emulator's.
- Real keyboards' own behavior (Turkish layouts, composing keyboards) is
  covered by the phone procedure's manual checks; CI sends Turkish letters,
  emoji and composing text through the input method connection.
- Multi-touch gestures and accessibility (screen readers) are not handled.
- iOS.
