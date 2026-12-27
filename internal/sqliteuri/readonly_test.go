package sqliteuri

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestOpenReadOnlyPreservesLiteralPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions %20 #1.db")
	writer, err := sql.Open("sqlite", path)
	testenv.Must(t, err)
	defer writer.Close()
	_, err = writer.Exec("CREATE TABLE sessions (id TEXT PRIMARY KEY)")
	testenv.Must(t, err)
	db, err := OpenReadOnly(path)
	testenv.Must(t, err)
	defer db.Close()

	var count int
	testenv.Must(t, db.QueryRow("SELECT count(*) FROM sessions").Scan(&count))
	if _, err := db.Exec("DELETE FROM sessions"); err == nil || !strings.Contains(err.Error(), "readonly") {
		t.Fatalf("DELETE: got %v, want a read-only database error", err)
	}
}
