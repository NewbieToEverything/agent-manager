package lifecyclehook

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/YoanWai/agent-manager/internal/store"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestMigrateWritesAPrivateFileAndSetsTheMarkerAfter(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t)
	command := "curl -d \"$AM_BODY\" ntfy.sh/topic ']]'"
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, command))
	testenv.Must(t, st.SetSetting(store.NotifyCommandShownKey, command))
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	path := filepath.Join(dir, HooksFile)
	info, err := os.Stat(path)
	testenv.Must(t, err)
	// Windows reports 0666 for any writable file, so only POSIX can check it.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", info.Mode().Perm())
	}
	file, err := Load(dir)
	testenv.Must(t, err)
	hook := file.Hooks[0]
	argv, err := migratedArgv(command)
	testenv.Must(t, err)
	if len(file.Hooks) != 1 || hook.Event != EventNotification || len(hook.Events) != 0 || hook.Timeout.String() != "15s" || !slices.Equal(hook.Command, argv) {
		t.Fatalf("hooks = %+v", file.Hooks)
	}
	marker, err := st.Setting(store.NotifyCommandMigratedKey)
	if err != nil || marker != command {
		t.Fatalf("marker = %q, %v", marker, err)
	}
	shown, err := st.HooksShown()
	if err != nil || len(shown) != 1 || shown[0] != Fingerprint(EventNotification, hook.Command) {
		t.Fatalf("shown = %v, %v", shown, err)
	}
	before, err := os.ReadFile(path)
	testenv.Must(t, err)
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	after, err := os.ReadFile(path)
	testenv.Must(t, err)
	if string(before) != string(after) {
		t.Fatal("a second start rewrote hooks.toml")
	}
	testenv.Must(t, os.Remove(path))
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("deleting hooks.toml restored the command")
	}
}

func TestMigrateLeavesTheMarkerUnsetWhenTheWriteFails(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t)
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, "echo hi"))
	previous := writeHooksFile
	writeHooksFile = func(string, []byte, os.FileMode) error { return os.ErrPermission }
	t.Cleanup(func() { writeHooksFile = previous })
	if err := MigrateNotifyCommand(dir, st); err == nil {
		t.Fatal("a failed write reported success")
	}
	marker, err := st.Setting(store.NotifyCommandMigratedKey)
	if err != nil || marker != "" {
		t.Fatalf("marker = %q, %v", marker, err)
	}
	if _, err := os.Stat(filepath.Join(dir, HooksFile)); !os.IsNotExist(err) {
		t.Fatal("hooks.toml exists after a failed write")
	}
	writeHooksFile = previous
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	marker, err = st.Setting(store.NotifyCommandMigratedKey)
	if err != nil || marker != "echo hi" {
		t.Fatalf("marker after retry = %q, %v", marker, err)
	}
}

func TestCarryNotifyCommandStoresTheFailureUntilARunSucceeds(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t)
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, "echo hi"))
	previous := writeHooksFile
	writeHooksFile = func(string, []byte, os.FileMode) error { return os.ErrPermission }
	t.Cleanup(func() { writeHooksFile = previous })
	CarryNotifyCommand(dir, st)
	reason, err := st.Setting(store.NotifyCommandFailedKey)
	if err != nil || reason != os.ErrPermission.Error() {
		t.Fatalf("stored failure = %q, %v", reason, err)
	}
	writeHooksFile = previous
	CarryNotifyCommand(dir, st)
	if reason, err := st.Setting(store.NotifyCommandFailedKey); err != nil || reason != "" {
		t.Fatalf("failure after a good run = %q, %v", reason, err)
	}
	if _, err := os.Stat(filepath.Join(dir, HooksFile)); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateNoticesAnExistingFile(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t)
	path := filepath.Join(dir, HooksFile)
	original := []byte("schema_version = 1\n# keep me\n")
	testenv.Must(t, os.WriteFile(path, original, 0o600))
	command := "echo keep"
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, command))
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	got, err := os.ReadFile(path)
	testenv.Must(t, err)
	if string(got) != string(original) {
		t.Fatalf("file changed to %q", got)
	}
	notice, err := st.Setting(store.NotifyCommandNotCarriedKey)
	if err != nil || !strings.Contains(notice, command) || !strings.Contains(notice, "already exists") {
		t.Fatalf("notice = %q, %v", notice, err)
	}
	marker, err := st.Setting(store.NotifyCommandMigratedKey)
	if err != nil || marker != command {
		t.Fatalf("marker = %q, %v", marker, err)
	}
	pasted := append(append([]byte{}, original...), notice+"\n"...)
	testenv.Must(t, os.WriteFile(path, pasted, 0o600))
	file, err := Load(dir)
	if err != nil {
		t.Fatalf("the file with the block pasted at its end: %v\n%s", err, pasted)
	}
	if len(file.Hooks) != 1 || file.Hooks[0].Event != EventNotification {
		t.Fatalf("hooks = %+v", file.Hooks)
	}
}

func TestMigrateKeepsAFileThatAppearedBeforeItsWrite(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t)
	command := "echo raced"
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, command))
	path := filepath.Join(dir, HooksFile)
	theirs := []byte("schema_version = 1\n# written in the meantime\n")
	previous := writeHooksFile
	writeHooksFile = func(target string, data []byte, perm os.FileMode) error {
		if err := os.WriteFile(target, theirs, 0o600); err != nil {
			return err
		}
		return previous(target, data, perm)
	}
	t.Cleanup(func() { writeHooksFile = previous })
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	assertKeptWithNotice(t, st, path, theirs, command)
}

func TestMigrateFinishesWhenAnotherStartWroteTheFileFirst(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t)
	command := "echo twice"
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, command))
	previous := writeHooksFile
	writeHooksFile = func(target string, data []byte, perm os.FileMode) error {
		// The other start creates the same file between the stat and this write.
		if err := previous(target, data, perm); err != nil {
			return err
		}
		return previous(target, data, perm)
	}
	t.Cleanup(func() { writeHooksFile = previous })
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	if _, err := Load(dir); err != nil {
		t.Fatal(err)
	}
	marker, err := st.Setting(store.NotifyCommandMigratedKey)
	if err != nil || marker != command {
		t.Fatalf("marker = %q, %v", marker, err)
	}
	if notice, err := st.Setting(store.NotifyCommandNotCarriedKey); err != nil || notice != "" {
		t.Fatalf("a file the other start wrote raised the not-carried notice: %q, %v", notice, err)
	}
}

func TestMigrateKeepsAFileAPendingMigrationDidNotWrite(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t)
	command := "echo interrupted"
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, command))
	testenv.Must(t, st.SetSetting(store.NotifyCommandMigratedKey, pendingPrefix+command))
	path := filepath.Join(dir, HooksFile)
	theirs := []byte("schema_version = 1\n# the user's own\n")
	testenv.Must(t, os.WriteFile(path, theirs, 0o600))
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	assertKeptWithNotice(t, st, path, theirs, command)
}

func assertKeptWithNotice(t *testing.T, st *store.Store, path string, theirs []byte, command string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(theirs) {
		t.Fatalf("file = %q, %v, want it kept as %q", got, err, theirs)
	}
	notice, err := st.Setting(store.NotifyCommandNotCarriedKey)
	if err != nil || !strings.Contains(notice, command) {
		t.Fatalf("notice = %q, %v", notice, err)
	}
	marker, err := st.Setting(store.NotifyCommandMigratedKey)
	if err != nil || marker != command {
		t.Fatalf("marker = %q, %v", marker, err)
	}
}

func TestMigrateResumeAfterAPendingMarker(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t)
	command := "echo resume"
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, command))
	testenv.Must(t, st.SetSetting(store.NotifyCommandMigratedKey, pendingPrefix+command))
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	if _, err := Load(dir); err != nil {
		t.Fatal(err)
	}
	marker, err := st.Setting(store.NotifyCommandMigratedKey)
	if err != nil || marker != command {
		t.Fatalf("marker = %q, %v", marker, err)
	}
}

func TestMigrateFinishesAPendingWriteWithoutANotice(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t)
	command := "echo written"
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, command))
	testenv.Must(t, st.SetSetting(store.NotifyCommandMigratedKey, pendingPrefix+command))
	body, _, err := migratedDocument(command)
	testenv.Must(t, err)
	testenv.Must(t, os.WriteFile(filepath.Join(dir, HooksFile), body, 0o600))
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	marker, err := st.Setting(store.NotifyCommandMigratedKey)
	if err != nil || marker != command {
		t.Fatalf("marker = %q, %v", marker, err)
	}
	notice, err := st.Setting(store.NotifyCommandNotCarriedKey)
	if err != nil || notice != "" {
		t.Fatalf("a file this migration wrote raised the not-carried notice: %q, %v", notice, err)
	}
}

func TestMigrateFinishingAPendingWriteKeepsTheCommandShown(t *testing.T) {
	dir := t.TempDir()
	st := openStore(t)
	command := "echo acknowledged"
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, command))
	testenv.Must(t, st.SetSetting(store.NotifyCommandShownKey, command))
	testenv.Must(t, st.SetSetting(store.NotifyCommandMigratedKey, pendingPrefix+command))
	// The earlier start wrote the file and stopped before it claimed the shown fingerprint.
	body, argv, err := migratedDocument(command)
	testenv.Must(t, err)
	testenv.Must(t, os.WriteFile(filepath.Join(dir, HooksFile), body, 0o600))
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	shown, err := st.HooksShown()
	if err != nil || !slices.Contains(shown, Fingerprint(EventNotification, argv)) {
		t.Fatalf("shown = %v, %v, want the acknowledged command kept shown", shown, err)
	}
}

func TestTwoStoresMigrateOneFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	st1, err := store.Open(path)
	testenv.Must(t, err)
	st2, err := store.Open(path)
	testenv.Must(t, err)
	t.Cleanup(func() { st1.Close(); st2.Close() })
	testenv.Must(t, st1.SetSetting(store.NotifyCommandKey, "echo once"))
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, st := range []*store.Store{st1, st2} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- MigrateNotifyCommand(dir, st)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		testenv.Must(t, err)
	}
	if _, err := Load(dir); err != nil {
		t.Fatal(err)
	}
	marker, err := st1.Setting(store.NotifyCommandMigratedKey)
	if err != nil || marker != "echo once" {
		t.Fatalf("marker = %q, %v", marker, err)
	}
	if notice, err := st1.Setting(store.NotifyCommandNotCarriedKey); err != nil || notice != "" {
		t.Fatalf("racing migrations raised the not-carried notice: %q, %v", notice, err)
	}
}
