# Changelog

## v3.0.0-rc.1 (release candidate; not yet published)

Release notes: [English](docs/RELEASE_3.0.0-rc.1.md), [Türkçe](docs/RELEASE_3.0.0-rc.1_TR.md).

Added: release packages for Android: `--release --keystore <file> --key-alias <alias>` signs with your key (passwords only from `AHDCODE_ANDROID_KEYSTORE_PASSWORD`/`AHDCODE_ANDROID_KEY_PASSWORD`, never on a command line), refuses the debug key and test hooks, and builds a non-debuggable APK or, with `--format aab`, an App Bundle (needs Google's bundletool, `AHDCODE_BUNDLETOOL`). See [Mobile](docs/MOBILE.md#debug-and-release-packages).

Added: iOS applications, built on macOS with Xcode: `--target ios-simulator` (a .app for the Simulator) and `--target ios-arm64` (an .ipa for iPhone and iPad, signed with `--sign-identity` and `--provisioning-profile`). See [Mobile](docs/MOBILE.md#ios).

Fixed (Android): a key typed right after the tap that focuses a text field could be lost, because it reached the screen before the text field had the focus (D12); such keys are now held until the tap is handled and delivered in order.

Fixed (Android): after keys (a hardware keyboard, Back, fast typing) the whole application could be drawn 12% darker, Android's focus highlight over the full-screen view (D13); the screen and the text field no longer show it.

Fixed: `JSON.parse` and `JSON.read` rejected a valid escaped surrogate pair such as `"\ud83d\ude00"` and could corrupt the text after one; the native runtime and the evaluator now decode pairs to one character and unpaired surrogates to U+FFFD. See [JSON](docs/JSON.md#parsing-and-reading).

Fixed: a Window opened and waited for inside another Window's callback never ran its own callbacks: they waited for the GUI turn that the outer callback held (present in v2.12.0, in every mode). The inner Window's callbacks now run while the outer callback is suspended in `wait()`, which also gives background tasks their turn meanwhile. See [GUI](docs/GUI.md).

Added (experimental): `ahdcode build --inprocess` and `ahdcode package --inprocess` link the SQLite engine into the program instead of starting the `ahdsqlite` helper; programs that still need another helper are rejected with `BCK008`, and a Go older than 1.26 is reported as `BCK006`. See [Packaging](docs/PACKAGING.md#experimental-in-process-runtime).

Added: `GUI.onPause` and `GUI.onResume` register the application's pause and resume handlers, shared by Windows and Canvases. A desktop never pauses an application, so existing programs are unaffected; see [GUI](docs/GUI.md#application-pause-and-resume).

Added (development): `ahdcode package --target android-arm64` (and `android-x64` for the emulator) builds an Android APK from a program with a GUI Window or a Graphics Canvas, signed with the Android debug key; Windows become screens, a tap is a click, Back closes the top screen, the system's pause and resume reach `GUI.onPause`/`GUI.onResume`, and the program runs in the application's private folder. The Android SDK and NDK are not included and must be installed separately. See [Mobile](docs/MOBILE.md).

Added (development): on Android, a focused TextInput, PasswordInput or TextArea is edited through an invisible Android text field that holds its text, so the on-screen keyboard's typing, deletions, corrections and composing text reach the field whole and in order, however fast keys arrive; desktops are unaffected. See [Mobile](docs/MOBILE.md).

Changed: the GUI and Graphics window drivers read the first finger on a touch screen as the pointer; desktops report no touches, so desktop behavior is unchanged.

Changed: the `ahdgui` helper is split into an engine-independent core and its Ebitengine window driver, and each Window now has its own font faces; helper behavior is unchanged. See the [v3.0 GUI engine decision](docs/plans/v3.0-gui-engine-decision.md).

## v2.12.0

Added the standalone checker and SQLite opening options. Bounded LSP workspace discovery and corrected cross-file locations and edits. Strengthened private-file serving defaults, public mount isolation and Windows Studio bootstrap permissions. Corrected Windows junction resolution and disk inspection for file paths. See the [English](docs/RELEASE_2.12.0.md) and [Turkish](docs/RELEASE_2.12.0_TR.md) release notes.

## v2.11.0

[Web deployment, local HTTPS and PWA release notes](docs/RELEASE_2.11.0.md).
