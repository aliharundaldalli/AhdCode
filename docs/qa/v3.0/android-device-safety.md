# Running AhdCode's Android tests on a personal phone — safety review

Date: 2026-12-03. Reviewed: `tooling/android/run_device_tests.sh`,
`tooling/android/restore_device_settings.sh`,
`tooling/android/collect_device_report.sh` and every device command in
`internal/packaging/android_device_test.go`.

## Result

The tests act only on AhdCode's own test applications and on five settings
they save first and put back. They use no root, no bootloader, no system
files, no other application's data, accounts or files, and change no
permissions. The review found seven risks for a personal phone; all are
fixed (§3) and the fixes are tested against a simulated phone (§4). The
tests have not yet been run on a real phone.

## 1. What runs on the phone

All through `adb`, with the user's own USB-debugging authorization; nothing
is pushed to or pulled from the phone's storage.

| Operation | Commands | Scope |
| --- | --- | --- |
| Read device facts | `getprop` (model, Android version, ABIs), `pidof`, `pm path` | read only |
| Install, start, stop, remove the test applications | `install -r -t`, `am start`, `am force-stop`, `uninstall` | only `dev.ahdcode.test.gui`, `.canvas`, `.keyboard`, `.sqlite`, `.release` (the run refuses to start if any is already installed) |
| Drive the test applications | `input tap`, `input swipe`, `input text`, `input keyevent` (Back, Home, Delete) | sent only while a test application has the focus (checked before each command; otherwise the test stops without sending) |
| Drive the test keyboard hook | `am broadcast -a dev.ahdcode.test.keyboard.IME_TEST` | received only by the test application; the receiver accepts only adb's shell (`DUMP` permission) and exists only in test builds |
| Change settings (saved first, put back) | `settings put`/`delete` | `system accelerometer_rotation`, `system user_rotation`, `secure show_ime_with_hard_keyboard`, `secure default_input_method`, `secure enabled_input_methods` |
| Turn keyboards off and on | `ime list -s`, `ime disable`, `ime enable`, `ime set` | the phone's enabled keyboards, off for about 20 s during one step; the saved list and default are put back |
| Read the log | `logcat -T <now>` (filtered to AhdCode's tags and the test application) | read only; the log is never cleared |
| Screenshots | `screencap` | taken while a test application is on screen; saved in the results folder |
| Diagnostics on failure | `dumpsys window`, `input`, `input_method`, `SurfaceFlinger`, `package <test app>`; `run-as <test app> ls`; `ls /data/data/<test app>/files` | read only; reports keep only lines about the test application and the system's own windows |

Never used: `adb root`, `remount`, `reboot`, `fastboot`, `setprop`, `rm`,
`pm clear`, `pm grant`/`revoke`, `appops`, `svc`, `wm`, `push`/`pull`,
`content` writes, `logcat -c`.

## 2. Settings and cleanup

`run_device_tests.sh` writes the five settings' values to
`<results>/settings-before.txt` before anything changes, and on **every
exit** — success, a failed test, Ctrl-C, a terminal closed — runs
`restore_device_settings.sh`, which puts each value back exactly (or
deletes the setting if it was not set), re-selects the saved keyboard,
removes the test applications, and then reads every setting again and
prints `ok` or `DIFFERENT` for each. Each test also puts back what it
changed when it ends, so a single failing test does not leave the phone
changed for the next one.

If the phone is disconnected during a run, the restore cannot reach it; the
script prints the command to run once it is connected again:

```bash
tooling/android/restore_device_settings.sh <results>/settings-before.txt
```

## 3. Risks found and fixed

| # | Risk | Fix |
| --- | --- | --- |
| R1 | `adb logcat -c` cleared the phone's whole log buffer (every application's log) | removed; the test reads from its start time and skips lines before its own start marker |
| R2 | Taps, typing and Delete keys would act on whatever was in front: another application, an opened notification, the lock screen | before each input command the test checks that a test application has the focus; otherwise it stops without sending |
| R3 | An interrupted run (Ctrl-C, crash, cable) skipped the tests' own clean-up: rotation locked, keyboards possibly off, test applications installed | settings saved first and put back by the script on every exit, then checked; a separate restore command |
| R4 | Test applications stayed installed after the run | removed on every exit |
| R5 | Failure reports copied the whole device log, every window and the activity list: other applications' names and log text | on a personal phone (`AHDCODE_TEST_PRIVATE_DEVICE=1`, set by the script) every report keeps only the test application's lines, AhdCode's tags and system windows; the collector does the same unless `--full`; no screenshot unless a test application is on screen |
| R6 | A different application installed under a `dev.ahdcode.test.*` id would be replaced and removed | the run refuses to start if any of the five ids is installed |
| R7 | Started on a locked screen, input would go to the lock screen | the run refuses to start while the lock screen or the notification shade has the focus |

Also fixed while testing the scripts: inside the settings loops, `adb
shell` read the loop's own input, so only the first setting would have been
saved and restored; every such call now reads from `/dev/null`.

## 4. How the scripts were tested

Against a simulated phone (a stand-in `adb` that keeps settings and
packages in files, and a stand-in test run that changes the five settings,
turns the keyboards off and installs two test applications):

| Scenario | Result |
| --- | --- |
| tests pass | every setting back exactly (including a keyboard list with `:` and `;`), test applications removed, "as they were before" |
| a test fails | same |
| Ctrl-C during the tests | exit 130, same restore |
| phone disconnected during the run | restore cannot reach it and says so with the command; after reconnecting, that command restores everything and checks it |
| lock screen showing / a test id already installed / answer other than "yes" | refused, no changing command sent |

`TestKeepPrivateReportsOnlyTheTestApplication` checks the report filter.
None of this replaces a run on a real phone, which has not been done.

## 5. What remains the owner's

- **USB debugging** stays allowed for this computer after the run; to
  withdraw it: Developer options → Revoke USB debugging authorizations,
  and turn USB debugging off.
- The phone shows the test applications for 30–60 minutes; do not use it
  meanwhile. Notifications may appear on screenshots: turning on Do Not
  Disturb for the run avoids that (and turning it off afterwards is yours).
- The results folder stays on your computer; look at the screenshots
  before sending it.
