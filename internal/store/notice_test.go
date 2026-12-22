package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestDismissNoticeMergesSortedUniqueIDs(t *testing.T) {
	st := newTestStore(t)
	if err := st.DismissNotice(""); err == nil {
		t.Fatal("empty notice id accepted")
	}
	testenv.Must(t, st.SetSetting(dismissedNoticesSetting, `["zeta","alpha","zeta"]`))
	testenv.Must(t, st.DismissNotice("middle"))
	testenv.Must(t, st.DismissNotice("alpha"))
	raw, err := st.Setting(dismissedNoticesSetting)
	testenv.Must(t, err)
	if raw != `["alpha","middle","zeta"]` {
		t.Fatalf("dismissed notices = %s", raw)
	}
}

func TestDismissNoticeMalformedSettingDoesNotOverwriteIt(t *testing.T) {
	st := newTestStore(t)
	testenv.Must(t, st.SetSetting(dismissedNoticesSetting, `{broken`))
	if err := st.DismissNotice("new"); err == nil {
		t.Fatal("malformed dismissed notices accepted")
	}
	raw, err := st.Setting(dismissedNoticesSetting)
	testenv.Must(t, err)
	if raw != `{broken` {
		t.Fatalf("malformed setting overwritten with %q", raw)
	}
}

func TestDismissNoticeMergesConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	const managerCount = 4
	const noticesPerManager = 12
	stores := make([]*Store, managerCount)
	for i := range stores {
		st, err := Open(path)
		testenv.Must(t, err)
		stores[i] = st
		t.Cleanup(func() { _ = st.Close() })
	}

	start := make(chan struct{})
	errs := make(chan error, managerCount)
	var writers sync.WaitGroup
	for manager, st := range stores {
		writers.Add(1)
		go func() {
			defer writers.Done()
			<-start
			for n := range noticesPerManager {
				if err := st.DismissNotice(fmt.Sprintf("manager-%d-notice-%02d", manager, n)); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	close(start)
	writers.Wait()
	close(errs)
	for err := range errs {
		testenv.Must(t, err)
	}

	raw, err := stores[0].Setting(dismissedNoticesSetting)
	testenv.Must(t, err)
	var got []string
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("decode dismissed notices: %v", err)
	}
	want := make([]string, 0, managerCount*noticesPerManager)
	for manager := range managerCount {
		for n := range noticesPerManager {
			want = append(want, fmt.Sprintf("manager-%d-notice-%02d", manager, n))
		}
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("dismissed notices lost concurrent writes:\n got %q\nwant %q", got, want)
	}
}

func TestSeeNoticeMergesWithAnotherWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	stores := make([]*Store, 2)
	for i := range stores {
		st, err := Open(path)
		testenv.Must(t, err)
		stores[i] = st
		t.Cleanup(func() { _ = st.Close() })
	}
	testenv.Must(t, stores[0].SeeNotice("whatsnew-v0.47.0"))
	testenv.Must(t, stores[1].SeeNotice("feed-tip"))
	if err := stores[1].SeeNotice(""); err == nil || err.Error() != "see notice: id is empty" {
		t.Fatalf("empty id error = %v", err)
	}
	raw, err := stores[0].Setting(seenNoticesSetting)
	testenv.Must(t, err)
	if raw != `["feed-tip","whatsnew-v0.47.0"]` {
		t.Fatalf("seen notices = %s", raw)
	}
	if dismissed, err := stores[0].Setting(dismissedNoticesSetting); err != nil || dismissed != "" {
		t.Fatalf("seeing a notice wrote the dismissed set: %q, %v", dismissed, err)
	}
}
