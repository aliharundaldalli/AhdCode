package sqliteproto

import _ "embed"

// Source is sqliteproto.go, copied verbatim into a generated workspace that
// links the SQLite engine in-process (see internal/sqliteengine).
//
//go:embed sqliteproto.go
var Source string
