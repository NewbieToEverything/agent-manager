// Package sqliteuri builds SQLite file URIs for existing databases.
package sqliteuri

import (
	"net/url"
	"path/filepath"
	"strings"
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
