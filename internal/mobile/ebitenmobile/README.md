# Ebitengine's binding tool, as AhdCode builds Android applications with it

This folder holds `cmd/ebitenmobile` from Ebitengine v2.10.2
(github.com/hajimehoshi/ebiten, Apache License 2.0, see `LICENSE`): its Go
files (stored as `*.go.txt` so they are not part of AhdCode's own build) and
the platform files it embeds (`files/`, written as `_files/` when used).
`ahdcode package --target android-*` writes it into the program's build
workspace and runs it there instead of fetching the tool.

## Changes made by AhdCode

Only `files/EbitenView.java`, in `startTextInput`:

1. When several seeds of the hidden text buffer are posted before the UI
   thread runs them, only the newest is applied. Every commit starts a new
   input method session, and each session posts a seed; an older seed applied
   after the keyboard had typed further letters into the buffer overwrote
   them, and Ebitengine then read the next edit as their deletion. Device
   tests lost one to three of 26 letters typed in a row (CI run 46693981461:
   "commit 1 bytes, replaced before true ... kept 37+0 bytes of 40+0").
2. A seed equal to the buffer's text does not call `setText`.

Nothing else differs from the upstream files; the test
`TestEbitenmobileCopyDiffersOnlyInStartTextInput` checks that.
