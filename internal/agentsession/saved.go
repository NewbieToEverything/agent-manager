package agentsession

import (
	"errors"
	"fmt"
	"os"
)

// ErrNoStore reports a CLI whose saved conversations the manager cannot read.
var ErrNoStore = errors.New("CLI keeps no conversations the manager reads")

// Launch is where and how a CLI starts: its directory, the variables it
// gets and the profile it runs under.
type Launch struct {
	Cwd     string
	Env     Env
	Profile string
}

// SavedIn reports whether store holds conversation id where launch starts
// the CLI called name.
func SavedIn(store Store, name, id string, launch Launch) (bool, error) {
	snapshot, err := store.Snapshot(launch)
	var failure listFailure
	if errors.As(err, &failure) {
		return false, fmt.Errorf("cannot read the conversations %s saved: %w", name, err)
	}
	if err != nil {
		return false, fmt.Errorf("cannot read the conversations %s saved", name)
	}
	_, saved := snapshot[id]
	return saved, nil
}

// FileSaved reports whether the file a CLI keeps a conversation in exists,
// given how looking for its path went.
func FileSaved(path string, err error) (bool, error) {
	if err == nil {
		_, err = os.Stat(path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
