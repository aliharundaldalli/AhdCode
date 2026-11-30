package packaging

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"ahdcode/internal/backend/golang"
)

// An --inprocess package of a SQLite program holds no helper at all, and the
// packaged program still opens, writes and reads its database with no
// ahdsqlite anywhere it could look.
func TestInProcessPackageHoldsNoSQLiteHelper(t *testing.T) {
	source := `bring SQLite
from SQLite bring Database
db: Database := SQLite.open("notes.db")
db.execute("CREATE TABLE IF NOT EXISTS notes (body TEXT NOT NULL)")
db.execute("INSERT INTO notes VALUES (?)", [SQLite.fromString("çay ☕")])
write("{db.query("SELECT COUNT(*) AS n FROM notes")[0]["n"].int()} {db.query("SELECT body FROM notes")[0]["body"].string()}")
db.close()
`
	result := Package(Options{Entry: project(t, source), Name: "Notes", Output: t.TempDir(), InProcess: true})
	if result.Application == "" {
		t.Fatalf("diagnostics %+v", result.Diagnostics)
	}
	if len(result.Helpers) != 0 {
		t.Fatalf("an --inprocess package bundled helpers %v", result.Helpers)
	}
	for _, path := range listTree(t, result.Application) {
		if strings.Contains(path, "ahdsqlite") {
			t.Fatalf("the package contains %s", path)
		}
	}
	layout := layoutFor("Notes", Targets[HostTarget()])
	program := filepath.Join(result.Application, layout.program, layout.executable)
	data := t.TempDir()
	for run, want := range []string{"1 çay ☕\n", "2 çay ☕\n"} {
		command := exec.Command(program)
		command.Dir = data
		command.Env = append(os.Environ(), "AHDCODE_SQLITE_RUNTIME="+filepath.Join(t.TempDir(), "no-such-ahdsqlite"), "PATH=")
		out, err := command.CombinedOutput()
		if err != nil || string(out) != want {
			t.Fatalf("run %d: %v %q, want %q", run+1, err, out, want)
		}
	}
}

func TestInProcessPackageRejectsGUI(t *testing.T) {
	result := Package(Options{Entry: project(t, guiSQLiteProgram), Name: "Ledger", Output: t.TempDir(), InProcess: true})
	if result.Application != "" {
		t.Fatalf("a GUI program was packaged with --inprocess: %s", result.Application)
	}
	for _, item := range result.Diagnostics {
		if item.Code == golang.CodeInProcessUnsupported && strings.Contains(item.Message, "GUI (the ahdgui helper)") {
			return
		}
	}
	t.Fatalf("want %s, got %+v", golang.CodeInProcessUnsupported, result.Diagnostics)
}
