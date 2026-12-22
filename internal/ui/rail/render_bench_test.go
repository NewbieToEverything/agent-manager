package rail_test

import (
	"fmt"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/YoanWai/agent-manager/internal/ui/rail"
)

// A profile used for months holds hundreds of archived rows. The rail lists
// none of them, so a frame should not pay for them once per group row.
func BenchmarkRenderOverStoredSessions(b *testing.B) {
	for _, archived := range []int{0, 600} {
		b.Run(fmt.Sprintf("archived%d", archived), func(b *testing.B) {
			model := storedSessionsModel(archived)
			ctx := renderContext(113, 60)
			var frame rail.Frame
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				frame = model.Render(ctx, frame)
			}
		})
	}
}

func storedSessionsModel(archived int) rail.Model {
	const groups, live = 18, 22
	born := time.Now().Add(-time.Hour)
	var snapshot rail.Snapshot
	for group := range groups {
		snapshot.Groups = append(snapshot.Groups, fmt.Sprintf("group%02d", group))
	}
	for i := range live + archived {
		session := rail.Session{
			ID: fmt.Sprintf("s%04d", i), Name: fmt.Sprintf("session %d", i), Tool: "codex",
			Group: snapshot.Groups[i%groups], Status: "idle", CreatedAt: born, LastStatusAt: born,
			PaneLine: "the last line this agent printed",
		}
		if i >= live {
			session.Archived, session.Status = true, "dead"
		}
		snapshot.Sessions = append(snapshot.Sessions, session)
	}
	model := rail.New(nil)
	model.Reconcile(snapshot)
	return model
}

// The listing of a host's sessions is as large as everything stored for it.
// A frame that made one for every group row would pass every other test and
// cost a long-used profile megabytes a frame, so the cost of stored rows is
// held to a few listings whatever the number of groups on screen.
func TestRenderListsStoredSessionsOnceNotOncePerGroupRow(t *testing.T) {
	const archived = 600
	ctx := renderContext(113, 60)
	perRender := func(model rail.Model) uint64 {
		frame := model.Render(ctx, rail.Frame{})
		const renders = 20
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		for range renders {
			frame = model.Render(ctx, frame)
		}
		runtime.ReadMemStats(&after)
		return (after.TotalAlloc - before.TotalAlloc) / renders
	}
	without, with := perRender(storedSessionsModel(0)), perRender(storedSessionsModel(archived))
	listing := uint64(archived) * uint64(unsafe.Sizeof(rail.Session{}))
	if with > without+4*listing {
		t.Fatalf("%d archived rows cost a frame %d bytes more (%d against %d), over four listings of %d: the tree has 18 group rows",
			archived, with-without, with, without, listing)
	}
}
