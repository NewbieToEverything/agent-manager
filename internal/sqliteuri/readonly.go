// Package sqliteuri opens existing SQLite databases without writing to them.
package sqliteuri

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// ReadOnly preserves literal path characters such as % and #.
func ReadOnly(path string) string {
	slashed := filepath.ToSlash(path)
	// Without the leading slash SQLite reads a Windows drive as the URI authority.
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return (&url.URL{Scheme: "file", Path: slashed, RawQuery: "mode=ro"}).String()
}

// OpenReadOnly opens a tool's SQLite store read-only, so the manager's
// reads never contend with the tool's own writers.
func OpenReadOnly(path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("no database path")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", ReadOnly(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}
