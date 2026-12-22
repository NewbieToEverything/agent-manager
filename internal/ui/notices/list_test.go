package notices

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestActiveSortsKindsAndFillsSubtitles(t *testing.T) {
	expires := time.Date(2026, time.November, 20, 0, 0, 0, 0, time.UTC)
	src := Sources{
		Store: true,
		Update: Update{
			Version: "v0.45.0",
			Latest:  "v0.46.0",
			Available: ReleaseRange{Releases: []Release{
				{Version: "v0.45.1", Headline: "Older headline"},
				{Version: "v0.46.0", Headline: "A first-run setup"},
			}},
		},
		Feed: []Message{
			{ID: "feed-heads-up", Kind: KindHeadsUp, Title: "Heads up", Banner: "Config moves soon"},
			{ID: "feed-news", Kind: KindNews, Title: "Discord", Banner: "Agent Manager has a Discord now", Action: "Join on Discord", Expires: expires},
		},
		ConfigImportError: "bad key",
	}
	notices := NewPanel(map[string]bool{}, map[string]bool{}).Active(src)

	wantKinds := []Kind{KindRelease, KindNews, KindHeadsUp, KindHeadsUp}
	gotKinds := make([]Kind, len(notices))
	for i, notice := range notices {
		gotKinds[i] = notice.Kind
	}
	if !slices.Equal(gotKinds, wantKinds) {
		t.Fatalf("kinds = %v, want %v", gotKinds, wantKinds)
	}
	wantIDs := []string{"update-v0.46.0", "feed-news", "feed-heads-up", ConfigNotImported}
	if got := ids(notices); !slices.Equal(got, wantIDs) {
		t.Fatalf("ids = %v, want %v", got, wantIDs)
	}
	if notices[0].Subtitle != "A first-run setup" {
		t.Fatalf("release subtitle = %q", notices[0].Subtitle)
	}
	if notices[1].Subtitle != "Agent Manager has a Discord now" {
		t.Fatalf("news subtitle = %q", notices[1].Subtitle)
	}
	if notices[1].Action != "Join on Discord" || !notices[1].Expires.Equal(expires) {
		t.Fatalf("news action/expires = %q / %v", notices[1].Action, notices[1].Expires)
	}
	if notices[3].Subtitle != "Settings could not import it" {
		t.Fatalf("config warning subtitle = %q", notices[3].Subtitle)
	}
}

func TestActiveKeepsFeedOrderWithinAKind(t *testing.T) {
	src := Sources{
		Store:  true,
		Update: Update{Version: "v0.45.0"},
		Feed: []Message{
			{ID: "tip-b", Kind: KindTip},
			{ID: "news-b", Kind: KindNews},
			{ID: "tip-a", Kind: KindTip},
			{ID: "news-a", Kind: KindNews},
		},
	}
	got := ids(NewPanel(map[string]bool{}, map[string]bool{}).Active(src))
	want := []string{"news-b", "news-a", "tip-b", "tip-a"}
	if !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
}

func TestActivePutsPinnedFirstWithinItsKind(t *testing.T) {
	src := Sources{
		Store:  true,
		Update: Update{Version: "v0.45.0", Latest: "v0.46.0"},
		Feed: []Message{
			{ID: "news-a", Kind: KindNews},
			{ID: "tip-pinned", Kind: KindTip, Pinned: true},
			{ID: "news-pinned", Kind: KindNews, Pinned: true},
			{ID: "news-b", Kind: KindNews},
		},
	}
	got := ids(NewPanel(map[string]bool{}, map[string]bool{}).Active(src))
	want := []string{"update-v0.46.0", "news-pinned", "news-a", "news-b", "tip-pinned"}
	if !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
}

func TestActiveKeepsAPinnedMessageDismissedBeforeItWasPinned(t *testing.T) {
	src := Sources{
		Store:  true,
		Update: Update{Version: "v0.47.1"},
		Feed: []Message{
			{ID: "news-pinned", Kind: KindNews, Pinned: true},
			{ID: "news-a", Kind: KindNews},
		},
	}
	dismissed := map[string]bool{"news-pinned": true, "news-a": true}
	got := ids(NewPanel(dismissed, map[string]bool{}).Active(src))
	if !slices.Equal(got, []string{"news-pinned"}) {
		t.Fatalf("ids = %v, want only the pinned message", got)
	}
	src.Feed[0].Pinned = false
	if got := ids(NewPanel(dismissed, map[string]bool{}).Active(src)); len(got) != 0 {
		t.Fatalf("ids = %v, an unpinned message keeps its dismissal", got)
	}
}

func TestActiveWhatsNewSubtitleIsTheNewestHeadline(t *testing.T) {
	src := Sources{
		Store:           true,
		WhatsNewVersion: "v0.46.0",
		WhatsNewFrom:    "v0.45.0",
		Update: Update{
			Version: "v0.46.0",
			Installed: ReleaseRange{Releases: []Release{
				{Version: "v0.46.0", Headline: "A first-run setup"},
			}},
		},
	}
	notices := NewPanel(map[string]bool{}, map[string]bool{}).Active(src)
	if len(notices) != 1 || notices[0].Kind != KindRelease || notices[0].Subtitle != "A first-run setup" {
		t.Fatalf("notices = %+v", notices)
	}
}

func TestActiveReleaseWithoutHeadlineHasNoSubtitle(t *testing.T) {
	src := Sources{Store: true, Update: Update{Version: "v0.45.0", Latest: "v0.46.0"}}
	notices := NewPanel(map[string]bool{}, map[string]bool{}).Active(src)
	if len(notices) != 1 || notices[0].Subtitle != "" {
		t.Fatalf("notices = %+v", notices)
	}
}

func TestActiveHookNoticesNameTheFailureAndANewOneChangesTheID(t *testing.T) {
	older := time.Date(2026, time.November, 11, 14, 2, 0, 0, time.Local)
	newer := older.Add(time.Minute)
	src := Sources{
		Store:            true,
		HooksConfigError: "hooks.toml: schema_version is required",
		NotifyNotCarried: "schema_version = 1\n\n[[hooks.notification]]",
		NotifyFailed:     "permission denied",
		HooksLog:         "/tmp/am/hooks.log",
		HookFailures: []HookFailure{
			{At: older, Event: "session_state", Command: "notify-state", Reason: "exit status 1"},
			{At: newer, Event: "session_kill", Command: "stop", Reason: "killed"},
		},
	}
	notices := NewPanel(map[string]bool{}, map[string]bool{}).Active(src)
	byID := map[string]Notice{}
	for _, notice := range notices {
		byID[notice.ID] = notice
	}
	failed, ok := byID["hook-failed-"+strconv.FormatInt(newer.UnixNano(), 10)]
	if !ok || failed.Kind != KindHeadsUp || failed.Subtitle != "14:03 session_kill stop: killed" {
		t.Fatalf("failure notice = %+v", failed)
	}
	if len(failed.Body) < 3 || failed.Body[1] != "14:02 session_state notify-state: exit status 1" || failed.Body[len(failed.Body)-1] != src.HooksLog {
		t.Fatalf("failure body = %#v", failed.Body)
	}
	var carry, failedCarry Notice
	for id, notice := range byID {
		if strings.HasPrefix(id, "notify-command-not-carried-") {
			carry = notice
		}
		if strings.HasPrefix(id, "notify-command-failed-") {
			failedCarry = notice
		}
	}
	if carry.ID == "" {
		t.Fatal("the carry-over notice is missing")
	}
	if failedCarry.Subtitle != "permission denied" || failedCarry.Body[len(failedCarry.Body)-1] != "permission denied" {
		t.Fatalf("failed carry-over notice = %+v", failedCarry)
	}
	var configID string
	for id, notice := range byID {
		if strings.HasPrefix(id, "hooks-config-") && notice.Title == "hooks.toml was not loaded" {
			configID = id
		}
	}
	if configID == "" {
		t.Fatalf("config notice missing from %v", byID)
	}
	src.HooksConfigError = "hooks.toml: unknown event \"nope\""
	again := NewPanel(map[string]bool{}, map[string]bool{}).Active(src)
	for _, notice := range again {
		if notice.ID == configID {
			t.Fatal("a new refusal kept the old notice id")
		}
	}
	// Same second as the last one, so seen or dismissed does not carry over.
	src.HookFailures = append(src.HookFailures, HookFailure{At: newer.Add(time.Millisecond), Event: "session_state", Command: "sh", Reason: "exit status 2"})
	moved := NewPanel(map[string]bool{}, map[string]bool{}).Active(src)
	found := false
	for _, notice := range moved {
		if notice.ID == "hook-failed-"+strconv.FormatInt(newer.Add(time.Millisecond).UnixNano(), 10) {
			found = true
		}
	}
	if !found {
		t.Fatal("a newer failure kept the old notice id")
	}
}

func TestActiveShowsANewCarryOverNoticeAfterTheOldOneWasDismissed(t *testing.T) {
	carryID := func(notices []Notice) string {
		for _, notice := range notices {
			if strings.HasPrefix(notice.ID, "notify-command-not-carried-") {
				return notice.ID
			}
		}
		return ""
	}
	src := Sources{Store: true, NotifyNotCarried: "[[hooks.notification]]\ncommand = [\"sh\", \"-c\", \"old\"]"}
	first := carryID(NewPanel(map[string]bool{}, map[string]bool{}).Active(src))
	if first == "" {
		t.Fatal("the carry-over notice is missing")
	}
	dismissed := map[string]bool{first: true}
	if hidden := carryID(NewPanel(dismissed, map[string]bool{}).Active(src)); hidden != "" {
		t.Fatalf("a dismissed carry-over notice came back as %s", hidden)
	}
	src.NotifyNotCarried = "[[hooks.notification]]\ncommand = [\"sh\", \"-c\", \"new\"]"
	if again := carryID(NewPanel(dismissed, map[string]bool{}).Active(src)); again == "" || again == first {
		t.Fatalf("a different notify_command raised %q after %q was dismissed", again, first)
	}
}

func TestActiveNightlyOffersUpdateWithChanges(t *testing.T) {
	src := Sources{
		Store: true,
		Update: Update{
			Nightly:   true,
			Version:   "nightly-12345678",
			Latest:    "nightly-abcdef01",
			URL:       RepoURL + "/releases/tag/nightly-abcdef01",
			Available: ReleaseRange{Releases: []Release{{Headline: "Nightly abcdef01", Changes: []Change{{Kind: KindFix, Text: "Keep nightly changes"}}}}},
		},
	}
	active := NewPanel(nil, nil).Active(src)
	if len(active) != 1 || active[0].Title != "Nightly abcdef01 available" || !active[0].IsUpdate() {
		t.Fatalf("nightly notices = %+v", active)
	}
	if len(active[0].Releases) != 1 || active[0].Headline != "Nightly abcdef01" {
		t.Fatalf("nightly notice = %+v", active[0])
	}
	assertGuideWithoutCommand(t, active[0].Body, "return to stable")

	src.Update.Latest = ""
	src.WhatsNewVersion = src.Update.Version
	active = NewPanel(nil, nil).Active(src)
	if len(active) != 1 || active[0].Title != "Updated to Nightly 12345678" {
		t.Fatalf("installed nightly notices = %+v", active)
	}
	assertGuideWithoutCommand(t, active[0].Body, "return to stable")
}

func assertGuideWithoutCommand(t *testing.T, lines []string, wants ...string) {
	t.Helper()
	body := strings.Join(lines, " ")
	if strings.Contains(body, "agent-manager ") || strings.Contains(body, "--channel") {
		t.Fatalf("notice body %q spells out a command", body)
	}
	for _, want := range append(wants, "installation guide") {
		if !strings.Contains(body, want) {
			t.Fatalf("notice body %q lacks %q", body, want)
		}
	}
}

func TestActiveUnlistedNightlyExplainsRecoveryWithoutOfferingAnUpdate(t *testing.T) {
	src := Sources{Store: true, Update: Update{Nightly: true, Unlisted: true, Version: "nightly-12345678", Checked: true}}
	active := NewPanel(nil, nil).Active(src)
	if len(active) != 1 || active[0].IsUpdate() || active[0].Kind != KindHeadsUp || active[0].Title != "Nightly 12345678 is no longer listed" {
		t.Fatalf("unlisted notices = %+v", active)
	}
	assertGuideWithoutCommand(t, active[0].Body, "latest published nightly", "which can be older", "return to stable")
	if active[0].Action != "Read about nightly builds" || !strings.HasSuffix(active[0].URL, "/docs/install.md#experimental-nightly-archives") {
		t.Fatalf("unlisted notice points at %q via %q, want the nightly section of the installation guide", active[0].URL, active[0].Action)
	}
	dismissed := NewPanel(map[string]bool{active[0].ID: true}, nil).Active(src)
	if len(dismissed) != 0 {
		t.Fatalf("dismissed unlisted notice came back: %+v", dismissed)
	}
	src.Update.Unlisted = false
	if active := NewPanel(nil, nil).Active(src); len(active) != 0 {
		t.Fatalf("listed nightly shows %+v", active)
	}
}
