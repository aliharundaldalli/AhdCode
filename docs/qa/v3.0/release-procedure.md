# AhdCode 3.0 — publishing a mobile application (owner's procedure)

These are the steps that need the owner's accounts, keys or devices, which
neither the repository nor CI holds. Nothing here is run by CI, and no step
publishes anything by itself: uploading to a store is always a separate,
deliberate act. Commands assume macOS or Linux; iOS steps need macOS with
Xcode.

## Android (Google Play)

1. **Upload key (once).** Create it outside any repository and back it up
   somewhere safe; losing it means asking Google to reset the upload key.

   ```bash
   read -rs AHDCODE_ANDROID_KEYSTORE_PASSWORD && export AHDCODE_ANDROID_KEYSTORE_PASSWORD
   ```

   ```bash
   keytool -genkeypair -keystore ~/keys/notes-upload.p12 -storetype PKCS12 -alias upload \
     -keyalg RSA -keysize 3072 -validity 10000 -storepass:env AHDCODE_ANDROID_KEYSTORE_PASSWORD \
     -dname "CN=Your Name, O=Your Organization"
   ```

2. **Tools.** `ahdcode doctor mobile` must report every Android line `ok`;
   for an App Bundle also download `bundletool-all-<version>.jar` from
   Google's bundletool releases and `export AHDCODE_BUNDLETOOL=/path/to/it`.

3. **Build.** Raise `--version-code` for every upload.

   ```bash
   ahdcode package notes.ahd --target android-arm64 --release --format aab \
     --keystore ~/keys/notes-upload.p12 --key-alias upload --version-code 3 --version-name 1.2
   ```

4. **Check before uploading.** Install a release APK built the same way on a
   real phone (`--format apk`, then `adb install -r dist/notes.apk`) and run
   the [phone procedure](android-device-procedure.md)'s manual checks with
   it.

5. **Upload** `dist/notes.aab` in the Play Console (internal testing track
   first). Enrol in Play App Signing when asked; Google then holds the app
   signing key, and your key stays the upload key. The Play Console's
   pre-launch report runs the app on Google's devices; read it before
   promoting the release.

## iOS (App Store and your own devices)

1. **Apple developer account**, an **App ID** for the bundle identifier
   (`--app-id`, such as `dev.example.notes`), a **certificate** (Apple
   Development for your devices, Apple Distribution for the App Store) in
   the login keychain, and a **provisioning profile** for that App ID and
   certificate (development profiles also list your devices' UDIDs). These
   come from developer.apple.com or Xcode's account settings; none of them
   belongs in a repository.

2. **Identity name.** `security find-identity -v -p codesigning` lists the
   identities in the keychain, such as `Apple Distribution: Your Name (TEAMID)`.

3. **Build.**

   ```bash
   ahdcode package notes.ahd --target ios-arm64 --release --app-id dev.example.notes \
     --sign-identity "Apple Distribution: Your Name (TEAMID)" \
     --provisioning-profile ~/profiles/notes-appstore.mobileprovision \
     --version-code 3 --version-name 1.2
   ```

   It writes `dist/notes.ipa`, signed with the identity and the
   entitlements the profile grants, and verified with `codesign`.

4. **Your own device first.** Build with a development identity and profile
   (without `--release` the test hooks are still not included; they exist
   only in AhdCode's own test builds), install with Apple Configurator or
   `xcrun devicectl device install app --device <UDID> dist/notes.ipa`, and
   run the [iOS device procedure](ios-device-procedure.md).

5. **Upload** with Transporter or `xcrun altool --upload-app` (an
   app-specific password or API key of your account), then TestFlight
   before App Store review.

## What the repository guarantees, and what it cannot

- No key, password, certificate or profile is stored in the repository or
  passed on a command line by AhdCode; `.gitignore` ignores `*.keystore`,
  `*.jks`, `*.p12`, `*.pfx`, `*.mobileprovision`, `*.apk`, `*.aab` and
  `*.ipa`.
- A release package has no test hooks and no trace switch, is not
  debuggable (Android), and is refused when signed with a debug key.
- Store review, device-specific behavior and the accounts themselves are
  outside what CI can check; see the Phase 3 QA report for what was and was
  not verified.
