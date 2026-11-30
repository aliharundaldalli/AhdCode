# AhdCode — Third-party notice for the SQLite standard module

The bundled `ahdsqlite` helper uses `github.com/ncruces/go-sqlite3` v0.35.4, a
CGO-free Go wrapper around SQLite. It is Copyright © 2023 Nuno Cruces and is
distributed under the MIT License; the upstream license is available at
<https://github.com/ncruces/go-sqlite3/blob/v0.35.4/LICENSE>.

That wrapper depends on `github.com/ncruces/go-sqlite3-wasm/v5` v5.0.35304,
a machine translation (via `wasm2go`) of the SQLite C library and its
supporting libraries into Go. SQLite itself (version 3.53.4) is in the public
domain (<https://sqlite.org/copyright.html>); the translated supporting code
retains its original licenses, and the remainder of that repository is
distributed under the MIT No Attribution License
(<https://github.com/ncruces/go-sqlite3-wasm/blob/v5.0.35304/LICENSE>).

By default the engine is linked into the helper only, not into stdlib-only
AhdCode generated workspaces. A program built with the experimental
`--inprocess` option links the same engine into the program itself, from the
exact pinned source embedded in AhdCode (`sqlitevendor`), together with
`github.com/ncruces/julianday` v1.0.0 (MIT License,
<https://github.com/ncruces/julianday/blob/v1.0.0/LICENSE>) and
`golang.org/x/sys` v0.47.0 (BSD 3-Clause License, Copyright 2009 The Go
Authors, <https://cs.opensource.google/go/x/sys/+/refs/tags/v0.47.0:LICENSE>).
An application distributed that way carries these notices. No system
`libsqlite3`, `sqlite3` executable, or CGO is used.
