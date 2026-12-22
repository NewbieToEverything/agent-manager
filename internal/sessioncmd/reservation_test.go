package sessioncmd

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/google/uuid"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestReservationsSurfaceOverlapWithoutBlockingIt(t *testing.T) {
	h := newStoreSessionHarness(t)
	rivalID := h.addSessionRow(t, "rival")
	held, err := h.sessions.Reserve(h.caller.ID, []string{"internal/store/*.go"}, "", "adding the inbox table", 0)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if len(held.Reserved) != 1 || len(held.Conflicts) != 0 {
		t.Fatalf("first reservation = %+v", held)
	}
	if !held.Reserved[0].Mine || held.Reserved[0].Mode != "exclusive" {
		t.Fatalf("reservation = %+v", held.Reserved[0])
	}

	// A literal path under a reserved glob is the collision worktrees miss.
	clash, err := h.sessions.Reserve(rivalID, []string{"internal/store/store.go"}, "", "", 0)
	if err != nil {
		t.Fatalf("Reserve rival: %v", err)
	}
	if len(clash.Conflicts) != 1 {
		t.Fatalf("overlap was not reported: %+v", clash)
	}
	if clash.Conflicts[0].Holder != "calling-agent" || clash.Conflicts[0].Note != "adding the inbox table" {
		t.Fatalf("conflict = %+v", clash.Conflicts[0])
	}
	// Advisory: the second lease is still granted, so neither agent is stuck.
	if len(clash.Reserved) != 1 {
		t.Fatalf("an advisory lease must still be granted: %+v", clash)
	}

	listed, err := h.sessions.Reservations(h.caller.ID)
	if err != nil {
		t.Fatalf("Reservations: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("listed = %+v", listed)
	}
}

func TestSharedLeasesOnlyClashWithExclusiveOnes(t *testing.T) {
	h := newStoreSessionHarness(t)
	rivalID := h.addSessionRow(t, "rival")
	if _, err := h.sessions.Reserve(h.caller.ID, []string{"docs/usage.md"}, "shared", "", 0); err != nil {
		t.Fatalf("Reserve shared: %v", err)
	}
	quiet, err := h.sessions.Reserve(rivalID, []string{"docs/usage.md"}, "shared", "", 0)
	if err != nil {
		t.Fatalf("Reserve second shared: %v", err)
	}
	if len(quiet.Conflicts) != 0 {
		t.Fatalf("two shared leases should not clash: %+v", quiet.Conflicts)
	}
	loud, err := h.sessions.Reserve(rivalID, []string{"docs/usage.md"}, "exclusive", "", 0)
	if err != nil {
		t.Fatalf("Reserve exclusive: %v", err)
	}
	if len(loud.Conflicts) != 1 {
		t.Fatalf("an exclusive lease over a shared one should clash: %+v", loud)
	}
	if _, err := h.sessions.Reserve(h.caller.ID, []string{"docs/usage.md"}, "sideways", "", 0); err == nil ||
		!strings.Contains(err.Error(), "unknown mode") {
		t.Fatalf("bad mode error = %v", err)
	}
	if _, err := h.sessions.Reserve(h.caller.ID, nil, "", "", 0); err == nil {
		t.Fatal("reserving nothing should be refused")
	}
	for _, ttl := range []time.Duration{-time.Minute, MaxReservationTTL + time.Minute} {
		if _, err := h.sessions.Reserve(h.caller.ID, []string{"docs/usage.md"}, "", "", ttl); err == nil ||
			!strings.Contains(err.Error(), "outside 0 to "+MaxReservationTTL.String()) {
			t.Fatalf("a %s lease = %v, want a refusal naming the bound", ttl, err)
		}
	}
}

func TestALapsedLeaseStopsBlockingAndReleaseClearsTheRest(t *testing.T) {
	h := newStoreSessionHarness(t)
	rivalID := h.addSessionRow(t, "rival")
	// A lease whose expiry is already behind us stands in for an agent that
	// died holding one, which is the case the whole advisory design rests on.
	lapsed := time.Now().Add(-time.Minute)
	if _, err := h.store.Reserve([]store.Reservation{{
		ID:         "lapsed01",
		SessionID:  rivalID,
		Pattern:    "internal/ui/*.go",
		Mode:       store.ReservationExclusive,
		AcquiredAt: lapsed.Add(-time.Hour),
		ExpiresAt:  lapsed,
	}}); err != nil {
		t.Fatalf("write a lapsed lease: %v", err)
	}
	fresh, err := h.sessions.Reserve(h.caller.ID, []string{"internal/ui/model.go"}, "", "", 0)
	if err != nil {
		t.Fatalf("Reserve after lapse: %v", err)
	}
	if len(fresh.Conflicts) != 0 {
		t.Fatalf("a lapsed lease still blocks: %+v", fresh.Conflicts)
	}

	if _, err := h.sessions.Reserve(h.caller.ID, []string{"a.go", "b.go"}, "", "", 0); err != nil {
		t.Fatalf("Reserve more: %v", err)
	}
	released, err := h.sessions.ReleaseFiles(h.caller.ID, []string{"a.go"})
	if err != nil || released != 1 {
		t.Fatalf("ReleaseFiles = %d, %v", released, err)
	}
	released, err = h.sessions.ReleaseFiles(h.caller.ID, nil)
	if err != nil || released != 2 {
		t.Fatalf("ReleaseFiles all = %d, %v", released, err)
	}
	listed, err := h.sessions.Reservations(h.caller.ID)
	if err != nil {
		t.Fatalf("Reservations: %v", err)
	}
	if len(listed) != 0 {
		t.Fatalf("leases survived a full release: %+v", listed)
	}
}

func TestReleasingBlankPathsDoesNotDropEveryLease(t *testing.T) {
	h := newStoreSessionHarness(t)
	if _, err := h.sessions.Reserve(h.caller.ID, []string{"a.go", "b.go"}, "", "", 0); err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	if _, err := h.sessions.ReleaseFiles(h.caller.ID, []string{"  "}); err == nil ||
		!strings.Contains(err.Error(), "omit paths entirely") {
		t.Fatalf("blank release error = %v", err)
	}
	listed, err := h.sessions.Reservations(h.caller.ID)
	if err != nil {
		t.Fatalf("Reservations: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("a blank path released real leases: %+v", listed)
	}
}

func reserveConflicts(t *testing.T, h *sessionHarness, sessionID string, patterns ...string) []Reservation {
	t.Helper()
	result, err := h.sessions.Reserve(sessionID, patterns, "", "", 0)
	if err != nil {
		t.Fatalf("Reserve %v: %v", patterns, err)
	}
	return result.Conflicts
}

func TestARelativeAndAnAbsolutePathToOneFileConflict(t *testing.T) {
	absolute := func(h *sessionHarness, rel string) string { return filepath.Join(h.caller.Cwd, rel) }
	for _, order := range []string{"relative first", "absolute first"} {
		t.Run(order, func(t *testing.T) {
			h := newStoreSessionHarness(t)
			rivalID := h.addSessionRow(t, "rival")
			first, second := "dir/file.md", absolute(h, "dir/file.md")
			if order == "absolute first" {
				first, second = second, first
			}
			reserveConflicts(t, h, h.caller.ID, first)
			if clash := reserveConflicts(t, h, rivalID, second); len(clash) != 1 || clash[0].Holder != "calling-agent" {
				t.Fatalf("conflicts = %+v, want the caller's lease", clash)
			}
		})
	}

	h := newStoreSessionHarness(t)
	rivalID := h.addSessionRow(t, "rival")
	held, err := h.sessions.Reserve(h.caller.ID, []string{"dir/*.md"}, "", "", 0)
	if err != nil {
		t.Fatalf("Reserve glob: %v", err)
	}
	if got := held.Reserved[0].Pattern; got != absolute(h, "dir/*.md") {
		t.Fatalf("stored pattern = %q, want it absolute with its wildcard", got)
	}
	if clash := reserveConflicts(t, h, rivalID, absolute(h, "dir/file.md")); len(clash) != 1 {
		t.Fatalf("an absolute literal under a relative glob did not clash: %+v", clash)
	}

	reserveConflicts(t, h, h.caller.ID, absolute(h, "dir/other.md"))
	released, err := h.sessions.ReleaseFiles(h.caller.ID, []string{"dir/other.md"})
	if err != nil || released != 1 {
		t.Fatalf("releasing by the relative form = %d, %v, want the absolute lease dropped", released, err)
	}
}

// A lease name such as /live/<host>/<service> is not a file in any checkout,
// so sessions in different directories must still meet on it, while one
// relative path names a different file in each.
func TestRootedNamesConflictAcrossDirectoriesAndRelativePathsDoNot(t *testing.T) {
	h := newStoreSessionHarness(t)
	elsewhere := uuid.NewString()[:8]
	if err := h.store.CreateSession(store.Session{
		ID: elsewhere, Name: "other-worktree", Tool: h.caller.Tool, Cwd: t.TempDir(), Status: status.Idle,
	}); err != nil {
		t.Fatalf("create session row: %v", err)
	}
	reserveConflicts(t, h, h.caller.ID, "/live/vps/hermes", "dir/file.md")
	clash := reserveConflicts(t, h, elsewhere, "/live/vps/hermes", "dir/file.md")
	if len(clash) != 1 || clash[0].Pattern != "/live/vps/hermes" {
		t.Fatalf("conflicts = %+v, want the /live/ lease alone", clash)
	}
}

func TestADirectoryNamedLikeAGlobIsMatchedLiterally(t *testing.T) {
	for _, patterns := range [][2]string{{"dir/*.md", "dir/file.md"}, {"dir/file.md", "dir/*.md"}} {
		t.Run(patterns[0]+" first", func(t *testing.T) {
			h := newStoreSessionHarness(t)
			parent := t.TempDir()
			add := func(id, dir string) string {
				cwd := filepath.Join(parent, dir)
				testenv.Must(t, os.MkdirAll(cwd, 0o755))
				if err := h.store.CreateSession(store.Session{
					ID: id, Name: id, Tool: h.caller.Tool, Cwd: cwd, Status: status.Idle,
				}); err != nil {
					t.Fatalf("create session row: %v", err)
				}
				return id
			}
			holder, rival, sibling := add("cafe0001", "proj[1]"), add("cafe0002", "proj[1]"), add("cafe0003", "proj1")

			reserveConflicts(t, h, holder, patterns[0])
			if clash := reserveConflicts(t, h, sibling, patterns[1]); len(clash) != 0 {
				t.Fatalf("proj1 clashed with proj[1]: %+v", clash)
			}
			clash := reserveConflicts(t, h, rival, patterns[1])
			if len(clash) != 1 || clash[0].SessionID != holder {
				t.Fatalf("conflicts = %+v, want the lease in the same directory", clash)
			}
			if want := filepath.Join(parent, "proj[1]", patterns[0]); clash[0].Pattern != want {
				t.Fatalf("listed pattern = %q, want it unescaped: %q", clash[0].Pattern, want)
			}
			if released, err := h.sessions.ReleaseFiles(holder, []string{clash[0].Pattern}); err != nil || released != 1 {
				t.Fatalf("release by the listed path = %d, %v", released, err)
			}
		})
	}
}

func TestWindowsPathsShareOneSeparatorForm(t *testing.T) {
	if goruntime.GOOS != "windows" {
		t.Skip("drive letters are a Windows path form")
	}
	for pattern, want := range map[string]string{
		"dir/file.md":         `C:\repo\dir\file.md`,
		"C:/repo/dir/file.md": `C:\repo\dir\file.md`,
		"C:/repo/dir/*.md":    `C:\repo\dir\*.md`,
		"/live/vps/hermes":    "/live/vps/hermes",
	} {
		if got := AbsolutePattern(`C:\repo`, pattern); got != want {
			t.Errorf("AbsolutePattern(%q) = %q, want %q", pattern, got, want)
		}
	}
}
