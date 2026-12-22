package update

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
)

var nightlyTag = regexp.MustCompile(`^nightly-[0-9a-f]{8}$`)

func IsNightly(version string) bool { return nightlyTag.MatchString(version) }

func catalogHas(releases []Release, version string) bool {
	for _, release := range releases {
		if release.Version == version {
			return true
		}
	}
	return false
}

// Chronology says whether the catalog can place the running build among the
// releases it lists.
type Chronology uint8

const (
	ChronologyKnown Chronology = iota
	// ChronologyUnknown is a running nightly the catalog no longer lists, so
	// no listed nightly can be proven newer than it.
	ChronologyUnknown
)

// nightlySelection is how a nightly candidate was asked for. Only an explicit
// channel accepts a candidate whose order against the running build is unknown.
type nightlySelection uint8

const (
	newerNightly nightlySelection = iota
	explicitNightly
)

// NightlyUnlisted reports a running nightly that a catalog holding nightlies
// no longer lists, because it expired or was withdrawn.
func NightlyUnlisted(releases []Release, version string) bool {
	if !IsNightly(version) || catalogHas(releases, version) {
		return false
	}
	for _, release := range releases {
		if IsNightly(release.Version) {
			return true
		}
	}
	return false
}

// compareNightlies is a total order: publication time, then the release ID
// GitHub assigns in creation order, then the tag.
func compareNightlies(left, right Release) int {
	return cmp.Or(
		left.PublishedAt.Compare(right.PublishedAt),
		cmp.Compare(left.ID, right.ID),
		strings.Compare(left.Version, right.Version),
	)
}

func newestNightlyFirst(releases []Release) {
	sort.SliceStable(releases, func(i, j int) bool {
		return compareNightlies(releases[i], releases[j]) > 0
	})
}

func nightlyResult(current string, releases []Release, selection nightlySelection) Result {
	result := Result{}
	for _, release := range releases {
		if IsNightly(release.Version) {
			result.Releases = append(result.Releases, release)
		}
	}
	if len(result.Releases) == 0 {
		return result
	}
	newestNightlyFirst(result.Releases)
	newest := result.Releases[0]
	if NightlyUnlisted(result.Releases, current) {
		result.Chronology = ChronologyUnknown
		if selection == newerNightly {
			return result
		}
	} else if IsNightly(current) {
		for _, release := range result.Releases {
			if release.Version == current && compareNightlies(newest, release) <= 0 {
				return result
			}
		}
	}
	result.Latest, result.URL = newest.Version, newest.URL
	return result
}

// RefreshChannel selects a channel for this invocation without storing a preference.
func RefreshChannel(ctx context.Context, configDir, current, channel string) (Result, error) {
	if channel != "nightly" && channel != "stable" {
		return Result{}, errors.New("update: channel must be nightly or stable")
	}
	return check(ctx, configDir, current, true, channel)
}
