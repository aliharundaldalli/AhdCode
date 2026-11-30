package sqliteengine

import (
	_ "embed"
	"fmt"
	"strings"
)

//go:embed engine.go
var engineSource string

// protoImport is the one import of engine.go that names another AhdCode
// package.
const protoImport = `"ahdcode/internal/sqliteproto"`

// SourceForWorkspace returns engine.go for a generated workspace in which
// internal/sqliteproto lives at protoPath. Only that import line changes;
// everything else is the engine the ahdsqlite helper runs.
func SourceForWorkspace(protoPath string) (string, error) {
	if strings.Count(engineSource, protoImport) != 1 {
		return "", fmt.Errorf("the SQLite engine source must import %s exactly once", protoImport)
	}
	return strings.Replace(engineSource, protoImport, `"`+protoPath+`"`, 1), nil
}
