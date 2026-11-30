# Changelog

## Unreleased (v3.0 development)

Fixed: `JSON.parse` and `JSON.read` rejected a valid escaped surrogate pair such as `"\ud83d\ude00"` and could corrupt the text after one; the native runtime and the evaluator now decode pairs to one character and unpaired surrogates to U+FFFD. See [JSON](docs/JSON.md#parsing-and-reading).

## v2.12.0

Added the standalone checker and SQLite opening options. Bounded LSP workspace discovery and corrected cross-file locations and edits. Strengthened private-file serving defaults, public mount isolation and Windows Studio bootstrap permissions. Corrected Windows junction resolution and disk inspection for file paths. See the [English](docs/RELEASE_2.12.0.md) and [Turkish](docs/RELEASE_2.12.0_TR.md) release notes.

## v2.11.0

[Web deployment, local HTTPS and PWA release notes](docs/RELEASE_2.11.0.md).
