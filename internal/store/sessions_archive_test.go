package store

import "testing"

func TestArchivePreparedGroupUsesCaseSensitiveBoundary(t *testing.T) {
	st := newTestStore(t)
	for _, path := range []string{"Team", "Team/local", "team", "team/remote"} {
		if err := st.CreateGroup(path, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := st.ArchivePreparedSelection("", "Team", nil); err != nil {
		t.Fatal(err)
	}
	groups, err := st.Groups()
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range groups {
		want := group.Name == "Team" || group.Name == "Team/local"
		if group.Archived != want {
			t.Errorf("group %s archived = %t, want %t", group.Name, group.Archived, want)
		}
	}
}

func TestArchivePreparedTreeRejectsSameCountReplacement(t *testing.T) {
	st := newTestStore(t)
	root := sample("root", "group")
	if err := st.CreateSession(root); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		child := sample(id, "group")
		child.Tool = "terminal"
		if err := st.CreateSession(child); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PlaceSession("first", "group", "root"); err != nil {
		t.Fatal(err)
	}
	rows, err := st.ListSessions(true)
	if err != nil {
		t.Fatal(err)
	}
	prepared := SessionTree(rows, "root")
	other, err := Open(st.path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.PlaceSession("first", "group", ""); err != nil {
		t.Fatal(err)
	}
	if err := other.PlaceSession("second", "group", "root"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ArchivePreparedTree("root", "", prepared); err == nil {
		t.Fatal("archive accepted an unprepared replacement")
	}
	for _, id := range []string{"root", "first", "second"} {
		row, err := st.Get(id)
		if err != nil || row.Archived {
			t.Fatalf("row %s changed after refusal: %+v %v", id, row, err)
		}
	}
}
