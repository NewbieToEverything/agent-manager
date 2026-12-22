package store

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestReviewStatePersistsAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	st, err := Open(path)
	testenv.Must(t, err)
	want := ReviewState{
		Reviewed: map[string]uint64{"main.go": 42},
		Comments: []ReviewComment{{
			ID: "0123456789abcdef", File: "main.go", Line: 7, Excerpt: "return value", Text: "check the error",
			ContentHash: 42, Round: 2, Point: 1, Outdated: true,
		}},
		Round: ReviewRound{Number: 2, Scope: "unstaged", Fingerprint: 99},
	}
	testenv.Must(t, st.SetReviewState("session", "/repo", want))
	testenv.Must(t, st.Close())

	st, err = Open(path)
	testenv.Must(t, err)
	defer func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	}()
	got, err := st.ReviewState("session", "/repo")
	testenv.Must(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("review state = %#v, want %#v", got, want)
	}
}

func TestReviewCommentHandledKeepsTheComment(t *testing.T) {
	st := newTestStore(t)
	want := ReviewComment{
		ID: "0123456789abcdef", File: "main.go", Line: 7, Text: "check the error", Round: 2, Point: 1,
	}
	testenv.Must(t, st.SetReviewState("session", "/repo", ReviewState{Comments: []ReviewComment{want}}))
	if found, err := st.SetReviewCommentHandled("session", want.ID, true); err != nil || !found {
		t.Fatalf("mark handled = %v, %v", found, err)
	}
	state, err := st.ReviewState("session", "/repo")
	testenv.Must(t, err)
	if len(state.Comments) != 1 || !state.Comments[0].Resolved {
		t.Fatalf("handled comment should remain in history: %+v", state.Comments)
	}
	if found, err := st.SetReviewCommentHandled("session", want.ID, false); err != nil || !found {
		t.Fatalf("reopen = %v, %v", found, err)
	}
	state, err = st.ReviewState("session", "/repo")
	if err != nil || len(state.Comments) != 1 || state.Comments[0].Resolved {
		t.Fatalf("reopened comment = %+v, %v", state.Comments, err)
	}
	if found, err := st.SetReviewCommentHandled("session", "fedcba9876543210", true); err != nil || found {
		t.Fatalf("unknown comment = %v, %v", found, err)
	}
}

func TestReviewCommentHandledRejectsDuplicateIDs(t *testing.T) {
	st := newTestStore(t)
	const commentID = "0123456789abcdef"
	for _, root := range []string{"/one", "/two"} {
		testenv.Must(t, st.SetReviewState("session", root, ReviewState{Comments: []ReviewComment{{
			ID: commentID, File: "main.go", Line: 1, Text: "fix this", Round: 1, Point: 1,
		}}}))
	}
	if found, err := st.SetReviewCommentHandled("session", commentID, true); err == nil || found {
		t.Fatalf("duplicate comment id = found %v, err %v", found, err)
	}
	for _, root := range []string{"/one", "/two"} {
		state, err := st.ReviewState("session", root)
		if err != nil || state.Comments[0].Resolved {
			t.Fatalf("%s changed after ambiguous update: %+v, %v", root, state, err)
		}
	}
}

func TestMergeReviewStatePreservesConcurrentCommentStatus(t *testing.T) {
	const commentID = "0123456789abcdef"
	for _, tc := range []struct {
		name    string
		initial bool
		updated bool
	}{
		{name: "handled", updated: true},
		{name: "reopened", initial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newTestStore(t)
			testenv.Must(t, st.SetReviewState("session", "/repo", ReviewState{Comments: []ReviewComment{{
				ID: commentID, File: "main.go", Line: 7, Text: "fix this", Round: 1, Point: 1, Resolved: tc.initial,
			}}}))
			if found, err := st.SetReviewCommentHandled("session", commentID, tc.updated); err != nil || !found {
				t.Fatalf("update status = %v, %v", found, err)
			}
			testenv.Must(t, st.MergeReviewState("session", "/repo", ReviewState{Comments: []ReviewComment{
				{ID: commentID, File: "main.go", Line: 9, Text: "fix this", Round: 1, Point: 1, Resolved: tc.initial},
				{ID: "fedcba9876543210", File: "main.go", Line: 12, Text: "draft"},
			}}))
			state, err := st.ReviewState("session", "/repo")
			testenv.Must(t, err)
			if len(state.Comments) != 2 || state.Comments[0].Resolved != tc.updated || state.Comments[0].Line != 9 {
				t.Fatalf("merged state = %+v", state.Comments)
			}
		})
	}
}

func TestEmptyReviewStateDeletesRow(t *testing.T) {
	st := newTestStore(t)
	testenv.Must(t, st.SetReviewState("session", "/repo", ReviewState{
		Reviewed: map[string]uint64{"main.go": 42},
	}))
	testenv.Must(t, st.SetReviewState("session", "/repo", ReviewState{}))
	var count int
	testenv.Must(t, st.db.QueryRow(`SELECT COUNT(*) FROM review_states`).Scan(&count))
	if count != 0 {
		t.Fatalf("review state rows = %d, want 0", count)
	}
	testenv.Must(t, st.SetReviewState("session", "/repo", ReviewState{
		Reviewed: map[string]uint64{"main.go": 42},
	}))
	testenv.Must(t, st.MergeReviewState("session", "/repo", ReviewState{}))
	testenv.Must(t, st.db.QueryRow(`SELECT COUNT(*) FROM review_states`).Scan(&count))
	if count != 0 {
		t.Fatalf("review state rows after merge = %d, want 0", count)
	}
}

func TestDeleteSessionCleansReviewState(t *testing.T) {
	st := newTestStore(t)
	testenv.Must(t, st.CreateSession(sample("session", "group")))
	testenv.Must(t, st.SetReviewState("session", "/repo", ReviewState{
		Round: ReviewRound{Number: 1},
	}))
	testenv.Must(t, st.Delete("session"))
	got, err := st.ReviewState("session", "/repo")
	testenv.Must(t, err)
	if !reflect.DeepEqual(got, ReviewState{}) {
		t.Fatalf("review state after delete = %#v", got)
	}
}
