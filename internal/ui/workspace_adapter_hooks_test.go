package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/execution"
	"github.com/YoanWai/agent-manager/internal/lifecyclehook"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
)

func TestPollMessageCopiesHookNotices(t *testing.T) {
	at := time.Date(2026, 11, 11, 14, 2, 0, 0, time.UTC)
	msg := pollMessage(execution.Result{Snapshot: execution.Snapshot{
		HookFailures:     []store.HookFailure{{At: at, Event: "session_state", Command: "sh", Reason: "exit status 1"}},
		HooksConfigError: "hooks.toml: schema_version is required",
		NotifyNotCarried: "paste me",
		NotifyFailed:     "permission denied",
	}})
	refresh, ok := msg.(refreshMsg)
	if !ok {
		t.Fatalf("message = %T", msg)
	}
	if refresh.hooksConfigError == "" || refresh.notifyNotCarried != "paste me" || refresh.notifyFailed != "permission denied" || len(refresh.hookFailures) != 1 || refresh.hookFailures[0].Command != "sh" {
		t.Fatalf("refresh = %+v", refresh)
	}
}

func TestRefreshStoresHookNoticesBeforeItDropsAStaleListing(t *testing.T) {
	m := buildModel(t)
	at := time.Date(2026, 11, 11, 14, 2, 0, 0, time.UTC)
	m.routeRefreshMsg(refreshMsg{
		listedAt:         time.Unix(1, 0),
		hookFailures:     []store.HookFailure{{At: at, Event: "session_kill", Command: "stop", Reason: "killed"}},
		hooksConfigError: "hooks.toml: refused",
		notifyNotCarried: "paste me",
		notifyFailed:     "permission denied",
	})
	if m.notices.HooksConfigError != "hooks.toml: refused" || m.notices.NotifyNotCarried != "paste me" || m.notices.NotifyFailed != "permission denied" || len(m.notices.HookFailures) != 1 {
		t.Fatalf("log = %+v", m.notices.Log)
	}
	sources := m.noticeSources()
	if sources.HooksConfigError != m.notices.HooksConfigError || sources.NotifyFailed != "permission denied" || len(sources.HookFailures) != 1 || filepath.Base(sources.HooksLog) != lifecyclehook.LogFile {
		t.Fatalf("sources = %+v", sources)
	}
}

func TestPollMessageAndRefreshPreserveSnapshotWithDeliveryErr(t *testing.T) {
	deliveryErr := errors.New("dropped an unconfirmed message to bravo from alpha")
	msg := pollMessage(execution.Result{Snapshot: execution.Snapshot{
		ListedAt:    time.Unix(10, 0),
		Sessions:    []store.Session{{ID: "sess-a", Name: "alpha", Tool: "claude", Status: status.Working}},
		DeliveryErr: deliveryErr,
	}})
	refresh, ok := msg.(refreshMsg)
	if !ok {
		t.Fatalf("message = %T, want refreshMsg", msg)
	}
	if !errors.Is(refresh.deliveryErr, deliveryErr) {
		t.Fatalf("refresh.deliveryErr = %v, want %v", refresh.deliveryErr, deliveryErr)
	}

	m := buildModel(t)
	m.routeRefreshMsg(refresh)
	if len(m.workspace.sessions) != 1 || m.workspace.sessions[0].Status != status.Working {
		t.Fatalf("workspace.sessions = %+v, want sess-a working", m.workspace.sessions)
	}
	if !strings.Contains(m.errBar.text, "dropped an unconfirmed message") {
		t.Fatalf("errBar.text = %q, want delivery error text", m.errBar.text)
	}
}

func TestRefreshCombinesFollowWarningAndDeliveryErr(t *testing.T) {
	m := buildModel(t)
	m.routeRefreshMsg(refreshMsg{
		listedAt:      time.Unix(10, 0),
		followWarning: "follow failed for alpha",
		deliveryErr:   errors.New("dropped an unconfirmed message to bravo"),
	})
	if !strings.Contains(m.errBar.text, "dropped an unconfirmed message to bravo") || !strings.Contains(m.errBar.text, "follow failed for alpha") {
		t.Fatalf("errBar.text = %q, want both delivery error and follow warning", m.errBar.text)
	}
}
