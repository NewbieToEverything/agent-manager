package notices

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Update is what the root knows of releases: this build, a newer release,
// the ranges either side of it, and the refresh and self-update in flight.
type Update struct {
	Nightly bool
	// Unlisted is a running nightly the checked release list no longer holds.
	Unlisted   bool
	Version    string
	Latest     string
	URL        string
	Available  ReleaseRange
	Installed  ReleaseRange
	Checked    bool
	Refreshing bool
	Applying   bool
}

// Sources are the root facts the notice list is built from, copied so the
// panel never reaches into the store, the network or the key tables.
type Sources struct {
	Store  bool
	Update Update
	Feed   []Message
	// WhatsNewVersion and WhatsNewFrom mirror the persisted what's-new
	// settings; ConfigImportError is why an old config.toml was refused.
	WhatsNewVersion   string
	WhatsNewFrom      string
	ConfigImportError string
	HookFailures      []HookFailure
	HooksConfigError  string
	NotifyNotCarried  string
	NotifyFailed      string
	HooksLog          string
}

func newestHeadline(releases []Release) string {
	if len(releases) == 0 {
		return ""
	}
	return releases[len(releases)-1].Headline
}

func releaseCountLabel(releaseRange ReleaseRange) string {
	count := fmt.Sprint(len(releaseRange.Releases))
	if !releaseRange.Complete {
		count += "+"
	}
	return count
}

const nightlyReturn = "This build follows nightlies. The installation guide explains how to return to stable."

func unlistedNightly(version string) Notice {
	return Notice{
		ID:       "nightly-unlisted-" + version,
		Kind:     KindHeadsUp,
		Subtitle: "Newer nightlies cannot be confirmed",
		Title:    "Nightly " + strings.TrimPrefix(version, "nightly-") + " is no longer listed",
		Body: []string{
			"The release list no longer includes this nightly, so no published",
			"nightly can be confirmed newer and none is offered here.",
			"",
			"The installation guide explains how to install the latest",
			"published nightly, which can be older, or return to stable.",
		},
		URL:    RepoURL + "/blob/main/docs/install.md#experimental-nightly-archives",
		Action: "Read about nightly builds",
	}
}

// Active is every notice the user has not dismissed, in display order.
func (p Panel) Active(src Sources) []Notice {
	if !src.Store {
		return nil
	}
	var notices []Notice
	if src.Update.Latest != "" {
		releaseRange := src.Update.Available
		title := bareVersion(src.Update.Latest) + " available"
		if len(releaseRange.Releases) > 1 {
			title = releaseCountLabel(releaseRange) + " releases available · " + bareVersion(src.Update.Latest)
		}
		var body []string
		if src.Update.Nightly {
			title = "Nightly " + strings.TrimPrefix(src.Update.Latest, "nightly-") + " available"
			body = []string{nightlyReturn}
		} else if len(releaseRange.Releases) == 0 {
			body = []string{"The generated change summary is not available yet; r refreshes it now."}
		}
		notices = append(notices, Notice{
			ID:            "update-" + src.Update.Latest,
			Nightly:       src.Update.Nightly,
			Kind:          KindRelease,
			Subtitle:      newestHeadline(releaseRange.Releases),
			Title:         title,
			Headline:      newestHeadline(releaseRange.Releases),
			ReleaseNotes:  true,
			Body:          body,
			Releases:      releaseRange.Releases,
			RangeComplete: releaseRange.Complete,
			Version:       src.Update.Latest,
			From:          src.Update.Version,
			URL:           src.Update.URL,
		})
	}
	if src.Update.Unlisted {
		notices = append(notices, unlistedNightly(src.Update.Version))
	}
	if src.WhatsNewVersion == src.Update.Version {
		releaseRange := src.Update.Installed
		title := "Updated to " + src.Update.Version
		if len(releaseRange.Releases) > 1 {
			title = "Updated across " + releaseCountLabel(releaseRange) + " releases · " + src.Update.Version
		}
		var body []string
		url := RepoURL + "/releases/tag/v" + strings.TrimPrefix(src.Update.Version, "v")
		if src.Update.Nightly {
			title = "Updated to Nightly " + strings.TrimPrefix(src.Update.Version, "nightly-")
			url = RepoURL + "/releases/tag/" + src.Update.Version
			body = []string{nightlyReturn}
		}
		if len(releaseRange.Releases) == 0 && !src.Update.Checked {
			body = append(body, "Loading the change summary from GitHub…")
		} else if len(releaseRange.Releases) == 0 {
			body = append(body, "No generated change summary was found; r refreshes GitHub now.")
		}
		notices = append(notices, Notice{
			ID:            "whatsnew-" + src.Update.Version,
			Nightly:       src.Update.Nightly,
			Kind:          KindRelease,
			Subtitle:      newestHeadline(releaseRange.Releases),
			Title:         title,
			Headline:      newestHeadline(releaseRange.Releases),
			ReleaseNotes:  true,
			Body:          body,
			Releases:      releaseRange.Releases,
			RangeComplete: releaseRange.Complete,
			Version:       src.Update.Version,
			From:          src.WhatsNewFrom,
			URL:           url,
		})
	}
	for _, msg := range src.Feed {
		notices = append(notices, Notice{
			ID:       msg.ID,
			Kind:     msg.Kind,
			Subtitle: msg.Banner,
			Title:    msg.Title,
			Accent:   msg.Accent,
			Body:     msg.Body,
			URL:      msg.URL,
			Action:   msg.Action,
			Pinned:   msg.Pinned,
			Expires:  msg.Expires,
		})
	}
	notices = append(notices, hookNotices(src)...)
	if src.ConfigImportError != "" {
		notices = append(notices, Notice{
			ID:       ConfigNotImported,
			Kind:     KindHeadsUp,
			Subtitle: "Settings could not import it",
			Title:    "Your config.toml was not carried into Settings",
			Body: []string{
				"The keys and the editor live in Settings now. A config.toml that",
				"names them is read once to carry them over, and yours was refused:",
				"",
				src.ConfigImportError,
				"",
				"The keys are the defaults and the editor is picked for you until",
				"you set them in Settings. The file is not read again, and is yours",
				"to delete.",
			},
			URL:    RepoURL + "/blob/main/docs/configuration.md",
			Action: "Read what Settings holds",
		})
	}
	kept := notices[:0]
	for _, n := range notices {
		if !p.dismissed[n.ID] || n.Pinned {
			n.Unread = !p.seen[n.ID]
			kept = append(kept, n)
		}
	}
	slices.SortStableFunc(kept, func(a, b Notice) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(pinRank(a), pinRank(b)))
	})
	return kept
}

func hookNotices(src Sources) []Notice {
	var notices []Notice
	if src.HooksConfigError != "" {
		sum := sha256.Sum256([]byte(src.HooksConfigError))
		notices = append(notices, Notice{
			ID:       "hooks-config-" + hex.EncodeToString(sum[:6]),
			Kind:     KindHeadsUp,
			Title:    "hooks.toml was not loaded",
			Subtitle: "Hooks did not run",
			Body: []string{
				"hooks.toml was not loaded.",
				"",
				src.HooksConfigError,
			},
			URL:    RepoURL + "/blob/main/docs/configuration.md",
			Action: "Read how hooks.toml is loaded",
		})
	}
	if len(src.HookFailures) > 0 {
		failures := src.HookFailures
		if len(failures) > 8 {
			failures = failures[len(failures)-8:]
		}
		newest := failures[len(failures)-1].At
		lines := make([]string, 0, len(failures)+2)
		for i := len(failures) - 1; i >= 0; i-- {
			failure := failures[i]
			lines = append(lines, failure.At.Local().Format("15:04")+" "+failure.Event+" "+failure.Command+": "+failure.Reason)
		}
		if src.HooksLog != "" {
			lines = append(lines, "", src.HooksLog)
		}
		notices = append(notices, Notice{
			ID:       "hook-failed-" + strconv.FormatInt(newest.UnixNano(), 10),
			Kind:     KindHeadsUp,
			Title:    "A hook command failed",
			Subtitle: lines[0],
			Body:     lines,
		})
	}
	if src.NotifyNotCarried != "" {
		sum := sha256.Sum256([]byte(src.NotifyNotCarried))
		notices = append(notices, Notice{
			ID:       "notify-command-not-carried-" + hex.EncodeToString(sum[:6]),
			Kind:     KindHeadsUp,
			Title:    "Your notify command was not carried over",
			Subtitle: "hooks.toml was already there",
			Body:     strings.Split(src.NotifyNotCarried, "\n"),
			URL:      RepoURL + "/blob/main/docs/configuration.md",
			Action:   "Read how hooks.toml replaces it",
		})
	}
	if src.NotifyFailed != "" {
		sum := sha256.Sum256([]byte(src.NotifyFailed))
		notices = append(notices, Notice{
			ID:       "notify-command-failed-" + hex.EncodeToString(sum[:6]),
			Kind:     KindHeadsUp,
			Title:    "Your notify command was not carried over",
			Subtitle: src.NotifyFailed,
			Body: []string{
				"Your notify_command could not be written into hooks.toml, so it",
				"does not run. The manager tries again on its next start.",
				"",
				src.NotifyFailed,
			},
			URL:    RepoURL + "/blob/main/docs/configuration.md",
			Action: "Read how hooks.toml replaces it",
		})
	}
	return notices
}

func pinRank(n Notice) int {
	if n.Pinned {
		return 0
	}
	return 1
}
