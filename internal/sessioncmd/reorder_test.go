package sessioncmd

import (
	"slices"
	"strings"
	"testing"
)

func TestReorderStepsAndPlacesSessionsAndGroups(t *testing.T) {
	h := newStoreSessionHarness(t)
	a, b, c := h.addSessionRow(t, "a"), h.addSessionRow(t, "b"), h.addSessionRow(t, "c")
	rootOrder := func() []string {
		listed, err := h.store.ListSessions(false)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		var ids []string
		for _, sess := range listed {
			if sess.Group == "" {
				ids = append(ids, sess.ID)
			}
		}
		return ids
	}

	if got, err := h.sessions.Reorder(h.caller.ID, c, -1, -1); err != nil || got != (Reordered{Kind: "session", Target: c, Position: 1, Siblings: 3}) {
		t.Fatalf("Reorder up = %+v, %v", got, err)
	}
	if got, err := h.sessions.Reorder("", a, 0, 2); err != nil || got.Position != 2 {
		t.Fatalf("Reorder to 2 = %+v, %v", got, err)
	}
	if order := rootOrder(); !slices.Equal(order, []string{c, b, a}) {
		t.Fatalf("root order = %v, want %v", order, []string{c, b, a})
	}
	if _, err := h.sessions.Reorder("", c, -1, -1); err == nil || !strings.Contains(err.Error(), "top of its level") {
		t.Fatalf("Reorder past the top = %v", err)
	}
	if _, err := h.sessions.Reorder("", c, 0, 3); err == nil || !strings.Contains(err.Error(), "past the last") {
		t.Fatalf("Reorder past the end = %v", err)
	}
	if err := h.store.SetArchived(b, true); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if _, err := h.sessions.Reorder("", b, 1, -1); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("Reorder of an archived session = %v", err)
	}
	if got, err := h.sessions.Reorder("", a, -1, -1); err != nil || got.Position != 0 || got.Siblings != 2 {
		t.Fatalf("Reorder past an archived sibling = %+v, %v", got, err)
	}

	for _, path := range []string{"alpha", "beta"} {
		if _, err := h.sessions.CreateGroup("", path, ""); err != nil {
			t.Fatalf("CreateGroup %s: %v", path, err)
		}
	}
	if got, err := h.sessions.Reorder("", "/beta/", 0, 0); err != nil || got != (Reordered{Kind: "group", Target: "beta", Position: 0, Siblings: 3}) {
		t.Fatalf("Reorder group to 0 = %+v, %v", got, err)
	}
	groups, err := h.store.Groups()
	if err != nil || groups[0].Name != "beta" {
		t.Fatalf("groups after reorder = %+v, %v", groups, err)
	}
	for _, target := range []string{"", "/", "nowhere"} {
		if _, err := h.sessions.Reorder("", target, 1, -1); err == nil {
			t.Fatalf("Reorder %q should be refused", target)
		}
	}
}

func TestReorderGroupSkipsArchivedSiblings(t *testing.T) {
	h := newStoreSessionHarness(t)
	existing, err := h.store.Groups()
	if err != nil {
		t.Fatalf("Groups: %v", err)
	}
	for _, path := range []string{"first", "filed", "last"} {
		if _, err := h.sessions.CreateGroup("", path, ""); err != nil {
			t.Fatalf("CreateGroup %s: %v", path, err)
		}
	}
	if err := h.store.SetGroupArchived("filed", true); err != nil {
		t.Fatalf("archive group: %v", err)
	}

	top := len(existing)
	want := Reordered{Kind: "group", Target: "last", Position: top, Siblings: top + 2}
	if got, err := h.sessions.Reorder("", "last", -1, -1); err != nil || got != want {
		t.Fatalf("Reorder past an archived group = %+v, %v, want %+v", got, err, want)
	}
	if _, err := h.sessions.Reorder("", "filed", -1, -1); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("Reorder of an archived group = %v", err)
	}
}
