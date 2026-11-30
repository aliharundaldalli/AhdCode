# Changelog

## Unreleased (v3.0 development)

Fixed: `JSON.parse` and `JSON.read` rejected a valid escaped surrogate pair such as `"\ud83d\ude00"` and could corrupt the text after one; the native runtime and the evaluator now decode pairs to one character and unpaired surrogates to U+FFFD. See [JSON](docs/JSON.md#parsing-and-reading).

Added (experimental): `ahdcode build --inprocess` and `ahdcode package --inprocess` link the SQLite engine into the program instead of starting the `ahdsqlite` helper; programs that still need another helper are rejected with `BCK008`, and a Go older than 1.26 is reported as `BCK006`. See [Packaging](docs/PACKAGING.md#experimental-in-process-runtime).

Added: `GUI.onPause` and `GUI.onResume` register the application's pause and resume handlers, shared by Windows and Canvases. A desktop never pauses an application, so existing programs are unaffected; see [GUI](docs/GUI.md#application-pause-and-resume).

Changed: the `ahdgui` helper is split into an engine-independent core and its Ebitengine window driver, and each Window now has its own font faces; helper behavior is unchanged. See the [v3.0 GUI engine decision](docs/plans/v3.0-gui-engine-decision.md).

## v2.12.0

Added the standalone checker and SQLite opening options. Bounded LSP workspace discovery and corrected cross-file locations and edits. Strengthened private-file serving defaults, public mount isolation and Windows Studio bootstrap permissions. Corrected Windows junction resolution and disk inspection for file paths. See the [English](docs/RELEASE_2.12.0.md) and [Turkish](docs/RELEASE_2.12.0_TR.md) release notes.

## v2.11.0

[Web deployment, local HTTPS and PWA release notes](docs/RELEASE_2.11.0.md).
