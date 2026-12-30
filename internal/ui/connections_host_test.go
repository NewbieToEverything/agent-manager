package ui

import (
	"slices"
	"testing"

	"github.com/YoanWai/agent-manager/internal/keybind"
	"github.com/YoanWai/agent-manager/internal/keybind/keybindtest"
	"github.com/YoanWai/agent-manager/internal/remote"
	"github.com/YoanWai/agent-manager/internal/store"
	uilink "github.com/YoanWai/agent-manager/internal/ui/connections/link"
	uirail "github.com/YoanWai/agent-manager/internal/ui/rail"
)

func TestRemoteFooterHitsFollowTheSelectedRow(t *testing.T) {
	m := &Model{rail: uirail.New(nil)}
	m.services.listKeys = keybind.DefaultList().
		With(keybind.Kill, keybindtest.Binding(t, "!")).
		With(keybind.Revive, keybindtest.Binding(t, "@")).
		With(keybind.Restore, keybindtest.Binding(t, "#"))
	m.ssh = uilink.New(testRemoteClient(t), []store.Connection{{Name: "box", Destination: "me@box"}})
	snapshot := boxSnapshot()
	snapshot.Terminals[0].Status = "dead"
	snapshot.Terminals[0].Running = false
	setHost(m, "box", uilink.Facts(remote.HostState{OK: true, Snapshot: snapshot}))

	for _, tc := range []struct {
		id       string
		archived bool
		want     []string
	}{
		{"t1", false, []string{"!", "r", "y"}},
		{"s2", false, []string{"!", "r", "y", "d", "@", "m", "a"}},
		{"s3", true, []string{"r", "y", "d", "m", "#"}},
	} {
		m.rail.SetArchived(tc.archived)
		m.rebuildRows()
		if !m.rail.Focus(boxSession(tc.id)) {
			t.Fatalf("missing SSH row %s", tc.id)
		}
		bar := paintLegend([]legendSection{m.rowLegend()}, 160, m.prefs.glyphMode)
		var keys []string
		for _, hit := range bar.Hits {
			keys = append(keys, hit.Key.String())
		}
		if !slices.Equal(keys, tc.want) {
			t.Errorf("SSH row %s: footer hits %q, want %q", tc.id, keys, tc.want)
		}
	}
}
