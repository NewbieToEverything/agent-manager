package store

import (
	"errors"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestAfterTurnErrorsReachTheCaller(t *testing.T) {
	st := newTestStore(t)
	missing := Session{ID: "gone"}
	if _, err := st.CompleteAfterTurn(missing); !errors.Is(err, ErrSessionGone) {
		t.Fatalf("completing a deleted session: %v", err)
	}
	if err := st.ClearStaleAfterTurn(missing); !errors.Is(err, ErrSessionGone) {
		t.Fatalf("clearing a deleted session: %v", err)
	}
	testenv.Must(t, st.Close())
	if _, err := st.CompleteAfterTurn(missing); err == nil || errors.Is(err, ErrSessionGone) {
		t.Fatalf("completing on a closed store: %v", err)
	}
	if err := st.ClearStaleAfterTurn(missing); err == nil || errors.Is(err, ErrSessionGone) {
		t.Fatalf("clearing on a closed store: %v", err)
	}
}

func TestCompleteAfterTurnOnlyRetiresTheEndedLaunch(t *testing.T) {
	for name, restarted := range map[string]bool{"same run": false, "new run": true} {
		t.Run(name, func(t *testing.T) {
			st := newTestStore(t)
			row := sample("target01", "")
			row.PendingInputs = []string{"launch note"}
			testenv.Must(t, st.CreateSession(row))
			now := time.Now()
			testenv.Must(t, st.RequestAfterTurn(row.ID, AfterTurnKill, now))
			ending, err := st.Get(row.ID)
			testenv.Must(t, err)
			// A replacement request matters only if it came from a new launch.
			if restarted {
				testenv.Must(t, st.RestartAgent(row.ID, "next", now.Add(time.Second)))
			}
			testenv.Must(t, st.RequestAfterTurn(row.ID, AfterTurnArchive, now.Add(2*time.Second)))
			got, err := st.CompleteAfterTurn(ending)
			testenv.Must(t, err)
			if restarted && got.AfterTurn != AfterTurnArchive {
				t.Fatal("the end of the old run erased the next run's request")
			}
			if !restarted && (got.AfterTurn != "" || len(got.PendingInputs) != 0) {
				t.Fatal("the end left work for a launch that is over")
			}
		})
	}
}
