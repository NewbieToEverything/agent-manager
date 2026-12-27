package watch

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// A serving control client owns an admitted command even when tmux rejects it:
// the caller may use a fallback only while no client is available.
func TestFocusWatchForwardDistinguishesUnavailableFromAdmitted(t *testing.T) {
	skipControlMode(t)
	driver := requireDriver(t)
	watch := newTestWatcher(driver, func(any) {})
	t.Cleanup(watch.Close)
	if available, err := watch.Forward("unserved", "display-message -p"); available || err != nil {
		t.Fatalf("unserved forward = available %v, err %v", available, err)
	}

	id := "forward" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, os.TempDir(), "", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	watch.SetFocus(id)
	if !testenv.WaitFor(5*time.Second, func() bool { return watch.Serving(id) }) {
		t.Fatal("control client never served the session")
	}

	command := `display-message -p -t ` + tmux.PaneTarget(id) + ` "#{session_name}"`
	if available, err := watch.Forward(id, command); !available || err != nil {
		t.Fatalf("served forward = available %v, err %v", available, err)
	}
	if available, err := watch.Forward(id, "not-a-real-tmux-command"); !available || err == nil {
		t.Fatalf("rejected forward = available %v, err %v", available, err)
	}
	if available, err := watch.Forward("left-behind", command); available || err != nil {
		t.Fatalf("forward for a pane the watcher left = available %v, err %v", available, err)
	}
}

// The pane's echo is released once its invisible update's frame has
// arrived, so the echo's frame waits on the watcher alone: held behind the
// frame budget, it could not arrive until that budget had passed since the
// update's frame.
func TestFocusWatchEchoesAQuietPaneAtOnce(t *testing.T) {
	driver, id, arrivals, watch := startFocusArrivalWatch(t)
	if err := driver.SendText(id, `bash -c '`+heldEchoPane+`'`); err != nil {
		t.Fatalf("SendText: %v", err)
	}

	waitFocusArrival(t, arrivals, "42ready")

	fastest := time.Hour
	for attempt := range 5 {
		time.Sleep(2 * frameBudget)
		for len(arrivals) > 0 {
			<-arrivals
		}
		key := string(rune('a' + attempt))
		token := "<" + key + ">"
		pressFocusKey(t, watch, id, key)
		update := waitFocusArrival(t, arrivals, "")
		if strings.Contains(update.preview, token) {
			t.Fatalf("the pane echoed %s before its release", token)
		}
		pressFocusKey(t, watch, id, ".")
		echoed := waitFocusArrival(t, arrivals, token)
		fastest = min(fastest, echoed.at.Sub(update.at))
	}
	if fastest >= frameBudget {
		t.Fatalf("echo came %v after the invisible update's frame, want under the %v frame budget", fastest, frameBudget)
	}
}

// The loop alone, on a virtual clock: an unchanged write's frame does not
// hold the echo that follows it past one capture gap.
func TestFocusWatchLoopEchoesAfterAnUnchangedWriteWithinACaptureGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		loop := startCaptureLoop(t)
		defer loop.close()
		synctest.Sleep(2 * frameBudget)
		loop.output("seed")
		loop.output("<a>")
		loop.wantFrames(2)
		time.Sleep(captureGap - time.Nanosecond)
		synctest.Wait()
		loop.wantFrames(2)
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		loop.wantFrames(3)
		if got := loop.frames()[2]; got.preview != "<a>" || got.at.Sub(loop.frames()[1].at) != captureGap {
			t.Fatalf("echo after invisible update = %+v", got)
		}
	})
}

// A focused pane streams at the frame budget; one only previewed beside the
// list streams on the live tick.
func TestFocusWatchSpacesAStreamByItsPace(t *testing.T) {
	for _, tt := range []struct {
		name string
		fast bool
		gap  time.Duration
	}{
		{"focused", true, frameBudget},
		{"previewed", false, 300 * time.Millisecond},
	} {
		t.Run(tt.name, func(t *testing.T) {
			driver, id, sends, watch := startFocusArrivalWatch(t)
			watch.Pace(tt.fast)

			waitFocusArrival(t, sends, "")

			if err := driver.SendText(id, "for i in $(seq 1 600); do echo line$i; sleep 0.005; done"); err != nil {
				t.Fatalf("SendText: %v", err)
			}
			waitFocusArrival(t, sends, "line1")
			var changes []time.Time
			shown := ""
			collect := time.After(6 * tt.gap)
			for collecting := true; collecting; {
				select {
				case got := <-sends:
					if got.preview != shown {
						shown = got.preview
						changes = append(changes, got.at)
					}
				case <-collect:
					collecting = false
				}
			}
			if len(changes) < 3 {
				t.Fatalf("stream changed the preview %d times in %v, want at least 3", len(changes), 6*tt.gap)
			}
			for index := 1; index < len(changes); index++ {
				if gap := changes[index].Sub(changes[index-1]); gap < tt.gap {
					t.Fatalf("previews %d and %d came %v apart, want at least %v", index-1, index, gap, tt.gap)
				}
			}
		})
	}
}

// Focusing a previewed pane takes the frame budget at once instead of
// waiting out the live tick the last capture set.
func TestFocusWatchPaceChangeWakesAPendingCapture(t *testing.T) {
	driver, id, arrivals, watch := startFocusArrivalWatch(t)
	if err := driver.SendText(id, "for i in $(seq 1 3000); do echo line$i; sleep 0.005; done"); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	waitFocusArrival(t, arrivals, "line1")
	liveTick := 300 * time.Millisecond
	fastest := time.Hour
	for range 3 {
		watch.Pace(false)
		time.Sleep(liveTick + frameBudget)
		for len(arrivals) > 0 {
			<-arrivals
		}
		previewed := waitFocusArrival(t, arrivals, "line")
		// Let the stream's next event start the wait on the live tick.
		time.Sleep(frameBudget / 2)
		watch.Pace(true)
		focused := waitFocusArrival(t, arrivals, "line")
		fastest = min(fastest, focused.at.Sub(previewed.at))
	}
	if bound := (frameBudget + liveTick) / 2; fastest >= bound {
		t.Fatalf("first focused frame came %v after the last previewed one, want under %v", fastest, bound)
	}
}

func TestFocusWatchSpacesUnchangedWritesByADisplayFrame(t *testing.T) {
	driver, id, sends, _ := startFocusArrivalWatch(t)

	waitFocusArrival(t, sends, "")

	spam := `clear; echo $((6*7))spam; bash -c 'for i in $(seq 1 1500); do printf "\033[?25h"; sleep 0.001; done'`
	if err := driver.SendText(id, spam); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	waitFocusArrival(t, sends, "42spam")
	var stamps []time.Time
	collect := time.After(time.Second)
	for collecting := true; collecting; {
		select {
		case got := <-sends:
			stamps = append(stamps, got.at)
		case <-collect:
			collecting = false
		}
	}
	if len(stamps) < 5 {
		t.Fatalf("writing pane produced %d previews in a second, want at least 5", len(stamps))
	}
	for index := 1; index < len(stamps); index++ {
		if gap := stamps[index].Sub(stamps[index-1]); gap < captureGap {
			t.Fatalf("previews %d and %d came %v apart, want at least %v", index-1, index, gap, captureGap)
		}
	}
}

// Refocusing another session stops the old watcher and serves the new one.
func TestFocusWatchRefocus(t *testing.T) {
	driver := requireDriver(t)
	stamp := strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	first, second := "fw1"+stamp, "fw2"+stamp
	for _, id := range []string{first, second} {
		if err := driver.Create(id, os.TempDir(), "", nil, 80, 24); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	t.Cleanup(func() { driver.Kill(first); driver.Kill(second) })

	var mu sync.Mutex
	var got []Frame
	watch := newTestWatcher(driver, func(msg any) {
		if preview, ok := msg.(Frame); ok {
			mu.Lock()
			got = append(got, preview)
			mu.Unlock()
		}
	})
	t.Cleanup(watch.Close)

	watch.SetFocus(first)
	watch.SetFocus(second)
	watch.Close()

	mu.Lock()
	defer mu.Unlock()
	for _, preview := range got {
		if preview.SessionID != first && preview.SessionID != second {
			t.Fatalf("preview for unknown session %q", preview.SessionID)
		}
	}
}

type focusArrival struct {
	at      time.Time
	preview string
}

func startFocusArrivalWatch(t *testing.T) (*tmux.Driver, string, <-chan focusArrival, *Watcher) {
	t.Helper()
	skipControlMode(t)
	driver := requireDriver(t)
	id := "timing" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, "/tmp", "", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	arrivals := make(chan focusArrival, 1024)
	watch := newTestWatcher(driver, func(msg any) {
		if preview, ok := msg.(Frame); ok && preview.SessionID == id {
			arrivals <- focusArrival{time.Now(), preview.Preview}
		}
	})
	t.Cleanup(watch.Close)
	watch.Pace(true)
	watch.SetFocus(id)
	return driver, id, arrivals, watch
}

// Each key is typed as soon as the last one's echo shows, so that echo has
// just changed the preview, and a stream variant changes it on every
// capture. The pane writes an invisible update per key and holds the echo
// until the test releases it, so no fork sits between two frames. A hold
// behind the frame budget would leave one gap from the last echo's frame to
// this one's longer than that budget.
func TestFocusWatchEchoesRepeatedInputBeforeTheFrameBudget(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%v", stream), func(t *testing.T) {
			driver, id, arrivals, watch := startFocusArrivalWatch(t)
			background := ""
			if stream {
				background = `while :; do printf "\033[s\033[1;1H%05d\033[u" "$((++i))"; sleep 0.004; done & `
			}
			testenv.Must(t, driver.SendText(id, `bash -c '`+background+heldEchoPane+`'`))
			previous := waitFocusArrival(t, arrivals, "42ready")
			var longest []time.Duration
			for attempt := range 12 {
				key := string(rune('a' + attempt))
				token := "<" + key + ">"
				watch.InputSent(id)
				pressFocusKey(t, watch, id, key)
				frame := waitFocusArrival(t, arrivals, "")
				if strings.Contains(frame.preview, token) {
					t.Fatalf("the pane echoed %s before its release", token)
				}
				gap := frame.at.Sub(previous.at)
				watch.InputSent(id)
				pressFocusKey(t, watch, id, ".")
				for !strings.Contains(frame.preview, token) {
					next := waitFocusArrival(t, arrivals, "")
					gap = max(gap, next.at.Sub(frame.at))
					frame = next
				}
				longest = append(longest, gap)
				previous = frame
			}
			slices.Sort(longest)
			if median := longest[len(longest)/2]; median >= frameBudget {
				t.Fatalf("median longest gap between frames from one echo to the next was %v, want under the %v frame budget", median, frameBudget)
			}
		})
	}
}

// The loop alone, on a virtual clock: after input, the echo's frame comes
// one capture gap after the frame before it, with or without a stream
// changing the pane.
func TestFocusWatchLoopEchoesRepeatedInputWithinACaptureGap(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%v", stream), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				loop := startCaptureLoop(t)
				defer loop.close()
				for attempt := range 12 {
					synctest.Sleep(2 * frameBudget)
					if stream {
						loop.output(fmt.Sprintf("stream%d", attempt))
					}
					loop.watch.InputSent(captureLoopFocusID)
					synctest.Wait()
					count := len(loop.frames())
					loop.output(loop.currentPane())
					if stream {
						time.Sleep(captureGap - time.Nanosecond)
						synctest.Wait()
						loop.wantFrames(count)
						time.Sleep(time.Nanosecond)
						synctest.Wait()
					}
					loop.wantFrames(count + 1)
					unchanged := loop.frames()[count]
					token := fmt.Sprintf("<%d>", attempt)
					loop.output(token)
					time.Sleep(captureGap - time.Nanosecond)
					synctest.Wait()
					loop.wantFrames(count + 1)
					time.Sleep(time.Nanosecond)
					synctest.Wait()
					loop.wantFrames(count + 2)
					got := loop.frames()[count+1]
					if got.preview != token || got.at.Sub(unchanged.at) != captureGap {
						t.Fatalf("echo %d = %+v after %+v", attempt, got, unchanged)
					}
				}
			})
		})
	}
}

func TestFocusWatchIgnoresInputForOtherPanesAndPolledMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		id     string
		polled bool
	}{
		{name: "other pane", id: "other"},
		{name: "polled", id: captureLoopFocusID, polled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				loop := startCaptureLoop(t)
				defer loop.close()
				loop.watch.polled = tc.polled
				synctest.Sleep(frameBudget)
				loop.output("stream")
				loop.wantFrames(2)
				loop.watch.InputSent(tc.id)
				synctest.Wait()
				loop.output("next")
				synctest.Sleep(frameBudget - time.Nanosecond)
				loop.wantFrames(2)
				synctest.Sleep(time.Nanosecond)
				loop.wantFrames(3)
			})
		})
	}
}

func TestFocusWatchForwardsInputAndCapturesReplyDuringOutput(t *testing.T) {
	driver, id, arrivals, watch := startFocusArrivalWatch(t)
	waitFocusArrival(t, arrivals, "")
	testenv.Must(t, driver.SendText(id, `stty -echo; (i=1; while [ "$i" -le 20 ]; do printf '%s-stream-%s\n' "$((6*7))" "$i"; i=$((i+1)); sleep 0.1; done) & `+
		`IFS= read -r key; printf '%s-reply-%s\n' "$((6*7))" "$key"; wait`))
	waitFocusArrival(t, arrivals, "42-stream-1")
	if available, err := watch.Forward(id, "send-keys -t "+tmux.PaneTarget(id)+" -- a Enter"); !available || err != nil {
		t.Fatalf("forwarded key = available %v, err %v", available, err)
	}
	watch.InputSent(id)
	waitFocusArrival(t, arrivals, "42-reply-a")
}

func TestFocusWatchWaitsForPaneOutputAfterInput(t *testing.T) {
	driver, id, arrivals, watch := startFocusArrivalWatch(t)
	testenv.Must(t, driver.SendText(id, `stty -echo; echo $((6*7))ready; exec sleep 10`))
	waitFocusArrival(t, arrivals, "42ready")
	time.Sleep(2 * frameBudget)
	for len(arrivals) > 0 {
		<-arrivals
	}
	if available, err := watch.Forward(id, "send-keys -t "+tmux.PaneTarget(id)+" -l a"); !available || err != nil {
		t.Fatal("control client did not accept input")
	}
	watch.InputSent(id)
	select {
	case got := <-arrivals:
		t.Fatalf("input without pane output produced a preview: %q", got.preview)
	case <-time.After(2 * frameBudget):
	}
}

func TestFocusWatchBoundsInputCapturesAndRestoresTheStreamBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		loop := startCaptureLoop(t)
		defer loop.close()
		for tick := range 500 {
			loop.watch.InputSent(captureLoopFocusID)
			synctest.Wait()
			loop.output(fmt.Sprintf("line%d", tick))
			time.Sleep(time.Millisecond)
			synctest.Wait()
		}
		loop.wantFrames(1 + 500/int(captureGap/time.Millisecond))
		for index := 1; index < len(loop.frames()); index++ {
			if gap := loop.frames()[index].at.Sub(loop.frames()[index-1].at); gap != captureGap {
				t.Fatalf("input capture gap = %v, want %v", gap, captureGap)
			}
		}
		time.Sleep(2 * frameBudget)
		synctest.Wait()
		loop.output("stream")
		for index := range 5 {
			previous := loop.frames()[len(loop.frames())-1]
			loop.output(fmt.Sprintf("next%d", index))
			count := len(loop.frames())
			synctest.Sleep(frameBudget - time.Nanosecond)
			loop.wantFrames(count)
			synctest.Sleep(time.Nanosecond)
			loop.wantFrames(count + 1)
			if gap := loop.frames()[count].at.Sub(previous.at); gap != frameBudget {
				t.Fatalf("stream capture gap = %v, want %v", gap, frameBudget)
			}
		}
	})
}

// heldEchoPane writes an invisible update for each key, as Codex, Muse and
// Oh My Pi do ahead of an echo, then echoes the key once the next key
// releases it.
const heldEchoPane = `echo $((6*7))ready; while IFS= read -rsn1 key; do printf "\033[?25h"; IFS= read -rsn1 release; printf "<%s>" "$key"; done`

// pressFocusKey types into the pane over the watcher's control client, so a
// key costs no forked tmux client.
func pressFocusKey(t *testing.T, watch *Watcher, id, key string) {
	t.Helper()
	if available, err := watch.Forward(id, "send-keys -t "+tmux.PaneTarget(id)+" -l "+key); !available || err != nil {
		t.Fatalf("send-keys %s: available %v, err %v", key, available, err)
	}
}

func waitFocusArrival(t *testing.T, arrivals <-chan focusArrival, contains string) focusArrival {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case got := <-arrivals:
			if strings.Contains(got.preview, contains) {
				return got
			}
		case <-deadline:
			t.Fatalf("no preview containing %q", contains)
		}
	}
}

// Regression: the UI loop calls setFocus from Update while the watcher may
// be blocked inside send (bubbletea's Send blocks until the same UI loop
// drains it). Refocusing must not wait on the watcher or the two deadlock.
func TestFocusWatchRefocusWhileSendBlocked(t *testing.T) {
	driver := requireDriver(t)
	id := "fwb" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, os.TempDir(), "", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	// Unbuffered and never drained until after setFocus, exactly like the
	// bubbletea msgs channel while Update is running.
	msgs := make(chan any)
	watch := newTestWatcher(driver, func(msg any) { msgs <- msg })

	sending := make(chan struct{}, 1)
	go func() {
		// Wait for the watcher's seed capture to block in send.
		time.Sleep(200 * time.Millisecond)
		sending <- struct{}{}
	}()
	watch.SetFocus(id)
	<-sending

	done := make(chan struct{})
	go func() {
		watch.SetFocus("")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("setFocus deadlocked against a blocked send")
	}
	// Drain so the watcher goroutine can finish its blocked send and exit.
	go func() {
		for range msgs {
		}
	}()
	watch.Close()
}

// A session whose control client cannot open goes into backoff instead of
// costing one tmux fork per poll pass; a deliberate act lifts the pause.
func TestFocusWatchBacksOffAfterFailure(t *testing.T) {
	requireDriver(t)
	// A private socket: the failed attach spins up a transient tmux server
	// that is mid-exit moments later, and on the shared socket that dying
	// server takes the next test's fresh session down with it.
	driver, err := tmux.NewWithSocket(testSocket + "backoff")
	if err != nil {
		t.Fatalf("NewWithSocket: %v", err)
	}
	id := "gone" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")

	watch := newTestWatcher(driver, func(any) {})
	t.Cleanup(watch.Close)

	// The session does not exist, so the attach fails and the watcher
	// releases its claim, marking the id failed.
	watch.SetFocus(id)
	if !testenv.WaitFor(5*time.Second, func() bool { return watch.Watching() != id }) {
		t.Fatal("failed watcher never released its claim")
	}

	// The next selection sync must not reopen inside the backoff window.
	failedAt := func() time.Time {
		watch.mu.Lock()
		defer watch.mu.Unlock()
		return watch.failedAt
	}
	firstFailure := failedAt()
	watch.SetFocus(id)
	if watch.Watching() == id {
		t.Fatal("failed session reopened without backoff")
	}

	// A deliberate focus lifts the pause: the retry spawns, fails against
	// the still-missing session, and stamps a fresh failure. The claim
	// itself may already be released again, so the new stamp is the
	// race-free evidence the attach was attempted.
	watch.RetryNow()
	watch.SetFocus(id)
	if !testenv.WaitFor(5*time.Second, func() bool { return failedAt().After(firstFailure) }) {
		t.Fatal("retryNow did not lift the backoff")
	}
}

// The watcher must deliver real cursor coordinates, not just a preview:
// an unquoted tmux format silently answers with tmux's default status
// message instead, which is exactly how the cursor went missing.
func TestFocusWatchReportsCursor(t *testing.T) {
	driver := requireDriver(t)
	id := "cur" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, os.TempDir(), "", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	msgs := make(chan any, 64)
	watch := newTestWatcher(driver, func(msg any) { msgs <- msg })
	t.Cleanup(watch.Close)
	watch.SetFocus(id)

	// Put the cursor somewhere unambiguous: a prompt line plus typed text
	// moves it off column zero.
	if err := driver.SendText(id, "echo cursor-probe"); err != nil {
		t.Fatalf("SendText: %v", err)
	}

	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-msgs:
			preview, ok := msg.(Frame)
			if !ok || preview.SessionID != id {
				continue
			}
			if !preview.CursorOK {
				continue
			}
			if preview.CursorY < 0 || preview.CursorX < 0 {
				t.Fatalf("nonsense cursor: %d,%d", preview.CursorX, preview.CursorY)
			}
			if preview.CursorY == 0 && preview.CursorX == 0 {
				// Still on the first cell; keep waiting for the shell to draw.
				continue
			}
			return
		case <-deadline:
			t.Fatal("no Frame ever carried a cursor position")
		}
	}
}

func TestFocusWatchHonorsHiddenCursor(t *testing.T) {
	if !tmux.ReportsCursorFlag {
		t.Skip(tmux.Binary + " does not report whether the cursor shows")
	}
	testenv.SkipPOSIXShell(t)
	driver := requireDriver(t)
	id := "hidecur" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	// Reset the pane first: shell startup output may leave its cursor below
	// row zero, which made this exact-coordinate assertion host-dependent.
	command := "printf '\\033[H\\033[2J\\033[?25lhidden-cursor'; exec sleep 10"
	if err := driver.Create(id, os.TempDir(), command, nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	msgs := make(chan any, 64)
	watch := newTestWatcher(driver, func(msg any) { msgs <- msg })
	t.Cleanup(watch.Close)
	watch.SetFocus(id)

	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-msgs:
			preview, ok := msg.(Frame)
			if !ok || preview.SessionID != id || !strings.Contains(preview.Preview, "hidden-cursor") {
				continue
			}
			if !preview.PaneStateOK || preview.CursorOK {
				continue
			}
			if preview.CursorX != len("hidden-cursor") || preview.CursorY != 0 {
				t.Fatalf("hidden cursor position = %d,%d", preview.CursorX, preview.CursorY)
			}
			return
		case <-deadline:
			t.Fatal("no hidden-cursor preview reported the cursor hidden")
		}
	}
}

func TestApplyPaneState(t *testing.T) {
	var msg Frame
	applyPaneState(&msg, "12,34,1,010,250,0,1,0\n")
	if !msg.PaneStateOK || !msg.CursorOK || msg.CursorX != 12 || msg.CursorY != 34 {
		t.Fatalf("pane state = %+v", msg)
	}
	if !msg.Mouse {
		t.Fatal("mouse flag 1 not read as pane-owned mouse")
	}
	if msg.History != 250 {
		t.Fatalf("historySize = %d, want 250", msg.History)
	}
	if msg.Motion {
		t.Fatal("a button-tracking pane read as tracking all motion")
	}

	// tmux reports 1003 in mouse_all_flag, the apps that want a pointer
	// move with every event.
	var motion Frame
	applyPaneState(&motion, "0,0,1,100,0,1,1,0")
	if !motion.PaneStateOK || !motion.Mouse || !motion.Motion {
		t.Fatalf("all-motion pane state = %+v", motion)
	}

	var plain Frame
	applyPaneState(&plain, "0,0,1,000,0,0,0,0")
	if !plain.PaneStateOK || plain.Mouse || plain.Motion || plain.History != 0 || !plain.CursorOK {
		t.Fatalf("plain pane state = %+v", plain)
	}

	// A multiplexer that never reports the flag leaves the position as the
	// caret: hiding it on a constant 0 would hide every caret.
	var hidden Frame
	applyPaneState(&hidden, "7,8,0,000,0,0,0,0")
	if !hidden.PaneStateOK || hidden.CursorOK != !tmux.ReportsCursorFlag || hidden.CursorX != 7 || hidden.CursorY != 8 {
		t.Fatalf("hidden cursor pane state = %+v, want its coordinates kept", hidden)
	}

	// tmux answers an unquoted format with its default status message;
	// that must never read as pane state.
	var bogus Frame
	applyPaneState(&bogus, "[am_x] 0:zsh, current pane 0 - (00:43)")
	if bogus.PaneStateOK || bogus.CursorOK || bogus.Mouse || bogus.History != 0 {
		t.Fatal("applyPaneState accepted tmux's default message")
	}
	applyPaneState(&bogus, "nonsense")
	if bogus.PaneStateOK || bogus.CursorOK {
		t.Fatal("applyPaneState accepted junk")
	}

	var badCursor Frame
	applyPaneState(&badCursor, "12,y,1,010,250,0,1,0")
	if badCursor.PaneStateOK || badCursor.CursorOK {
		t.Fatal("applyPaneState accepted a non-numeric cursor")
	}
	var badHistory Frame
	applyPaneState(&badHistory, "12,34,1,010,n,0,1,0")
	if badHistory.PaneStateOK || badHistory.History != 0 {
		t.Fatal("applyPaneState accepted a non-numeric history size")
	}
	var alternate Frame
	applyPaneState(&alternate, "0,0,1,000,250,0,0,1")
	if !alternate.PaneStateOK || !alternate.Alt {
		t.Fatalf("alternate-screen flag lost: %+v", alternate)
	}
}

// Trailing blank pane rows are content: dropping them shifts every line
// up, which is what made the pushed and polled captures disagree. The
// input is shaped like the control client's reply, a newline JOIN of the
// captured rows with no terminator, so a 3-row pane whose last two rows
// are blank arrives as "top line\n\n"; the old trim ate the final blank
// row, and a caret parked on the pane's bottom row pointed past the rows.
func TestControlCaptureKeepsTrailingBlankRows(t *testing.T) {
	pane := "top line\n\n"
	if got, want := MatchExecShape(pane), "top line\n\n\n"; got != want {
		t.Fatalf("MatchExecShape(%q) = %q, want %q", pane, got, want)
	}
	if got := len(strings.Split(strings.TrimSuffix(MatchExecShape(pane), "\n"), "\n")); got != 3 {
		t.Fatalf("kept %d rows, want 3", got)
	}
	// A pane whose last row carries text gains only the terminator.
	if got, want := MatchExecShape("a\nb"), "a\nb\n"; got != want {
		t.Fatalf("MatchExecShape(%q) = %q, want %q", "a\nb", got, want)
	}
}

// A session whose terminal is already gone is an expected state, not a
// failure: selecting its row stays quiet and leaves the id unclaimed so a
// later revive opens a fresh client.
func TestFocusWatchSkipsMissingSession(t *testing.T) {
	driver := requireDriver(t)
	id := "missing" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	msgs := make(chan any, 8)
	watch := newTestWatcher(driver, func(msg any) { msgs <- msg })
	t.Cleanup(watch.Close)

	watch.SetFocus(id)
	deadline := time.After(2 * time.Second)
	for {
		watch.mu.Lock()
		claimed, failed := watch.id, watch.failedID
		watch.mu.Unlock()
		if claimed == "" && failed == id {
			break
		}
		select {
		case msg := <-msgs:
			t.Fatalf("missing session produced a notification: %#v", msg)
		case <-deadline:
			t.Fatalf("watcher still claims %q, backed off %q", claimed, failed)
		case <-time.After(10 * time.Millisecond):
		}
	}
	select {
	case msg := <-msgs:
		t.Fatalf("missing session produced a notification: %#v", msg)
	default:
	}
}

// framesOf collects the frames pushed for id.
func framesOf(id string) (chan Frame, func(any)) {
	frames := make(chan Frame, 1024)
	return frames, func(msg any) {
		if frame, ok := msg.(Frame); ok && frame.SessionID == id {
			select {
			case frames <- frame:
			default:
			}
		}
	}
}

func waitFrame(t *testing.T, frames <-chan Frame, contains string, within time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	deadline := time.After(within)
	for {
		select {
		case frame := <-frames:
			if strings.Contains(frame.Preview, contains) {
				return time.Since(start)
			}
		case <-deadline:
			t.Fatalf("no frame showing %q within %v", contains, within)
			return 0
		}
	}
}

// requireLandedWriteCaptured lands a counted write on a served pane that no
// longer paints. The frames already pushed predate it, so the watcher has to
// capture again for one to catch up.
func requireLandedWriteCaptured(t *testing.T, watch *Watcher, id string, frames chan Frame) {
	t.Helper()
	// A frame captured after the landing would pass without the fix, so the
	// pane has to stop painting first.
	for quietBy := time.After(10 * time.Second); ; {
		select {
		case <-frames:
			continue
		case <-time.After(2 * frameBudget):
		case <-quietBy:
			t.Fatal("pane never went quiet")
		}
		break
	}
	if !watch.CountWrite(id, true) {
		t.Fatal("a forked write was not counted")
	}
	watch.WriteLanded(id)
	deadline := time.After(3 * time.Second)
	for {
		select {
		case frame := <-frames:
			if watch.CaughtUp(frame.Writes) {
				return
			}
		case <-deadline:
			t.Fatal("no caught-up frame within 3s of a write landing on a quiet pane")
		}
	}
}

// A forked write that lands after the pane last painted still gets a frame
// that shows it, so the caret is trusted again.
func TestFocusWatchCapturesAWriteLandingOnAQuietPane(t *testing.T) {
	skipControlMode(t)
	driver := requireDriver(t)
	id := "quiet" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, "/tmp", "", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	frames, send := framesOf(id)
	watch := newTestWatcher(driver, send)
	t.Cleanup(watch.Close)
	watch.Pace(true)
	watch.SetFocus(id)
	if err := driver.SendText(id, `stty -echo; echo $((6*7))ready; exec sleep 10`); err != nil {
		t.Fatal(err)
	}
	waitFrame(t, frames, "42ready", 5*time.Second)
	requireLandedWriteCaptured(t, watch, id, frames)
}

// A write that lands after focus moved on still changes whether the next
// pane's frames show every counted write, so the watcher on that pane hears
// it land.
func TestFocusWatchHearsAWriteLandForAPaneFocusLeft(t *testing.T) {
	watch := newTestWatcher(nil, func(any) {})
	watch.mu.Lock()
	watch.id, watch.polled = "s1", true
	watch.mu.Unlock()
	if !watch.CountWrite("s1", true) {
		t.Fatal("a forked write was not counted")
	}
	input := make(chan struct{}, 1)
	watch.mu.Lock()
	watch.id, watch.input = "s2", input
	watch.mu.Unlock()
	watch.WriteLanded("s1")
	select {
	case <-input:
	default:
		t.Fatal("the watcher on s2 was not woken when the write to s1 landed")
	}
}

// Only a write to the pane a watcher polls is counted, and the watcher
// hears it land: the frame it takes next carries the count, so the caret
// can be trusted once the frame shows every counted write.
func TestFocusWatchCountsWritesToThePolledPane(t *testing.T) {
	watch := newTestWatcher(nil, func(any) {})
	if watch.CountWrite("s1", false) {
		t.Fatal("a write was counted with no watcher polling the pane")
	}
	input := make(chan struct{}, 1)
	watch.mu.Lock()
	watch.id, watch.polled, watch.input = "s1", true, input
	watch.mu.Unlock()
	if watch.CountWrite("s2", false) {
		t.Fatal("a write to another pane was counted")
	}
	if !watch.CountWrite("s1", false) {
		t.Fatal("a write to the polled pane was not counted")
	}
	if watch.CaughtUp(0) {
		t.Fatal("a frame taken before the write landed was caught up")
	}
	watch.WriteLanded("s1")
	select {
	case <-input:
	default:
		t.Fatal("the watcher was not woken to look for the echo")
	}
	watch.mu.Lock()
	landed := watch.landed
	watch.mu.Unlock()
	if !watch.CaughtUp(landed) {
		t.Fatal("a frame taken once the write landed was not caught up")
	}
}

func TestFocusWatchPassesTheWatchedSessionsClipboard(t *testing.T) {
	skipControlMode(t)
	driver := requireDriver(t)
	if out, err := tmuxCmd("set-option", "-g", "set-clipboard", "on").CombinedOutput(); err != nil {
		t.Fatalf("set-clipboard on: %v: %s", err, out)
	}
	t.Cleanup(func() { tmuxCmd("set-option", "-gu", "set-clipboard").Run() })
	copies := make(chan clipboardMsg, 8)
	watch := newTestWatcher(driver, func(msg any) {
		if copied, ok := msg.(clipboardMsg); ok {
			copies <- copied
		}
	})
	t.Cleanup(watch.Close)

	stamp := strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	focused, background := "clipfocus"+stamp, "clipbg"+stamp
	for _, id := range []string{focused, background} {
		if err := driver.Create(id, os.TempDir(), "", nil, 80, 24); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
		t.Cleanup(func() { driver.Kill(id) })
	}
	watch.SetFocus(focused)
	if !testenv.WaitFor(5*time.Second, func() bool { return watch.Serving(focused) }) {
		t.Fatal("control client never served the session")
	}
	copyText := func(id, text string) {
		t.Helper()
		if err := driver.SendText(id, `printf '\033]52;c;%s\a' "$(printf `+text+` | base64)"`); err != nil {
			t.Fatalf("SendText: %v", err)
		}
	}

	copyText(background, "background")
	select {
	case got := <-copies:
		t.Fatalf("passed on %+v from a session out of focus", got)
	case <-time.After(time.Second):
	}
	copyText(focused, "hello")
	select {
	case got := <-copies:
		if got != (clipboardMsg{focused, "hello"}) {
			t.Fatalf("clipboard = %+v, want the focused session's hello", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the focused session's copy was not passed on")
	}

	if out, err := tmuxCmd("split-window", "-d", "-t", tmux.PaneTarget(focused), "/bin/sh").CombinedOutput(); err != nil {
		t.Fatalf("split-window: %v: %s", err, out)
	}
	splitTarget := strings.TrimSuffix(tmux.PaneTarget(focused), ".0") + ".1"
	if out, err := tmuxCmd("send-keys", "-t", splitTarget, `printf '\033]52;c;c3BsaXQ=\a'`, "Enter").CombinedOutput(); err != nil {
		t.Fatalf("split copy: %v: %s", err, out)
	}
	select {
	case got := <-copies:
		t.Fatalf("passed on %+v from another pane", got)
	case <-time.After(300 * time.Millisecond):
	}

	for _, setting := range []string{"external", "off"} {
		if out, err := tmuxCmd("set-option", "-g", "set-clipboard", setting).CombinedOutput(); err != nil {
			t.Fatalf("set-clipboard %s: %v: %s", setting, err, out)
		}
		copyText(focused, "ignored")
		select {
		case got := <-copies:
			t.Fatalf("passed on %+v under set-clipboard %s", got, setting)
		case <-time.After(300 * time.Millisecond):
		}
	}
	if out, err := tmuxCmd("set-option", "-g", "set-clipboard", "on").CombinedOutput(); err != nil {
		t.Fatalf("set-clipboard on: %v: %s", err, out)
	}
	watch.SetFocus(background)
	if !testenv.WaitFor(5*time.Second, func() bool { return watch.Serving(background) }) {
		t.Fatal("control client never served the new session")
	}
	copyText(focused, "oldfocus")
	copyText(background, "newfocus")
	select {
	case got := <-copies:
		if got != (clipboardMsg{background, "newfocus"}) {
			t.Fatalf("clipboard after switching focus = %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the new focused session's copy was not passed on")
	}
}

// Where the server keeps what it prints to a control client, a forked client
// reads the pane instead. Whichever reads, the frame has to be the same
// bytes: colors, wide cells, blank rows and the rows of history above them.
func TestFocusWatchFramesAgreeWhicheverClientReads(t *testing.T) {
	skipControlMode(t)
	testenv.SkipPOSIXShell(t)
	driver := requireDriver(t)
	id := "rd" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, os.TempDir(), "", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	if err := driver.SendText(id, `clear; i=0; while [ $i -lt 40 ]; do printf '\033[31mrow %d\033[0m 界 \033[1;44m bold on blue \033[0m\n' $i; i=$((i+1)); done; printf '\n\nreaders-agree\n\n'; exec sleep 600`); err != nil {
		t.Fatalf("SendText: %v", err)
	}

	read := func(keeps bool) (frame, history string, asked int) {
		t.Helper()
		msgs := make(chan any, 256)
		watch := newTestWatcher(driver, func(msg any) {
			select {
			case msgs <- msg:
			default:
			}
		})
		var questions atomic.Int32
		watch.keepsPrints = func(context.Context, *tmux.Control) bool {
			questions.Add(1)
			return keeps
		}
		defer watch.Close()
		watch.SetFocus(id)
		deadline := time.After(10 * time.Second)
		for {
			select {
			case msg := <-msgs:
				if lost, ok := msg.(lostMsg); ok {
					t.Fatalf("keeps=%t: watcher lost its client: %v", keeps, lost.err)
				}
				got, ok := msg.(Frame)
				if !ok || !strings.Contains(got.Preview, "\nreaders-agree\n") {
					continue
				}
				rows, ok := watch.History(id, 30)
				if !ok {
					t.Fatalf("keeps=%t: no history", keeps)
				}
				return got.Preview, rows, int(questions.Load())
			case <-deadline:
				t.Fatalf("keeps=%t: the pane's last row never arrived in a frame", keeps)
			}
		}
	}
	overControl, historyOverControl, _ := read(false)
	forked, historyForked, asked := read(true)
	if forked != overControl {
		t.Fatalf("frames differ:\n forked %q\ncontrol %q", forked, overControl)
	}
	if historyForked != historyOverControl {
		t.Fatalf("history differs:\n forked %q\ncontrol %q", historyForked, historyOverControl)
	}
	if !strings.Contains(forked, "\x1b[31mrow 39") || !strings.Contains(forked, "界") || !strings.HasSuffix(forked, "\n") {
		t.Fatalf("frame = %q, want the colored rows, the wide cell and the closing line break", forked)
	}
	if !strings.Contains(historyForked, "row 10") {
		t.Fatalf("history = %q, want rows above the screen", historyForked)
	}
	if asked == 0 {
		t.Fatal("the watcher never asked which client should read")
	}
}

// heardLines collects what a control client is sent, written by the process
// copying its stdout while the test reads.
type heardLines struct {
	mu   sync.Mutex
	text strings.Builder
}

func (h *heardLines) Write(data []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.text.Write(data)
}

func (h *heardLines) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.text.String()
}

// Reading a pane must not make tmux tell other control clients anything:
// tmux before 3.7 crashes when a control client is told something while it
// attaches (tmux/tmux#4980), and a watched pane is read many times a second.
// A capture into a paste buffer would do exactly that on every frame.
func TestFocusWatchReadsWithoutNotifyingOtherControlClients(t *testing.T) {
	skipControlMode(t)
	testenv.SkipPOSIXShell(t)
	driver := requireDriver(t)
	// %client-detached arrived in tmux 3.2.
	requireTmuxAtLeast(t, 3, 2)
	id := "qt" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, os.TempDir(), "", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	session, _, _ := strings.Cut(tmux.PaneTarget(id), ":")
	observer := tmuxCmd("-C", "attach-session", "-t", session)
	stdin, err := observer.StdinPipe()
	testenv.Must(t, err)
	heard := &heardLines{}
	observer.Stdout = heard
	if err := observer.Start(); err != nil {
		t.Fatalf("observer: %v", err)
	}
	t.Cleanup(func() {
		stdin.Close()
		observer.Wait()
	})
	waitHeard := func(what string, times int) {
		t.Helper()
		if !testenv.WaitFor(5*time.Second, func() bool { return strings.Count(heard.String(), what) >= times }) {
			t.Fatalf("the observing client never heard %q; it heard %q", what, heard.String())
		}
	}
	waitHeard("%session-changed", 1)
	detached := strings.Count(heard.String(), "%client-detached")

	for _, keeps := range []bool{false, true} {
		frames := make(chan struct{}, 256)
		watch := newTestWatcher(driver, func(msg any) {
			if _, ok := msg.(Frame); ok {
				select {
				case frames <- struct{}{}:
				default:
				}
			}
		})
		watch.keepsPrints = func(context.Context, *tmux.Control) bool { return keeps }
		watch.SetFocus(id)
		for frame := 0; frame < 4; frame++ {
			// Typed, not pasted: a paste goes through a buffer of its own.
			typed := tmuxCmd("send-keys", "-t", tmux.PaneTarget(id), fmt.Sprintf("echo read-%t-%d", keeps, frame), "Enter")
			if out, err := typed.CombinedOutput(); err != nil {
				t.Fatalf("send-keys: %v: %s", err, out)
			}
			select {
			case <-frames:
			case <-time.After(5 * time.Second):
				t.Fatalf("keeps=%t: no frame after the pane changed", keeps)
			}
		}
		if _, ok := watch.History(id, 20); !ok {
			t.Fatalf("keeps=%t: no history", keeps)
		}
		watch.Close()
	}
	// Each watcher's own client leaving is news to the observer; by then it
	// has heard everything the reads before it caused.
	waitHeard("%client-detached", detached+2)
	if text := heard.String(); strings.Contains(text, "%paste-buffer") {
		t.Fatalf("reading the pane changed a paste buffer, which every control client is told about:\n%s", text)
	}
}

// A client that closed before the command was written leaves the caller free to
// send it another way, since it cannot have run.
func TestForwardIsUnavailableOnceTheClientHasClosed(t *testing.T) {
	skipControlMode(t)
	driver := requireDriver(t)
	watch := newTestWatcher(driver, func(any) {})
	t.Cleanup(watch.Close)
	id := "closed" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	testenv.Must(t, driver.Create(id, os.TempDir(), "", nil, 80, 24))
	t.Cleanup(func() { driver.Kill(id) })
	control, err := driver.OpenControl(id)
	testenv.Must(t, err)
	testenv.Must(t, control.Close())
	watch.id, watch.control = id, control

	if available, err := watch.Forward(id, "send-keys -t "+tmux.PaneTarget(id)+" a"); available || err != nil {
		t.Fatalf("forward to a closed client = available %v, err %v", available, err)
	}
}
