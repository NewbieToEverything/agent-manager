package update

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestNightlyBetweenPublicationBounds(t *testing.T) {
	now := time.Now()
	releases := []Release{
		{Version: "nightly-1234abcd", PublishedAt: now.Add(time.Hour)},
		{Version: "v1.0.0", PublishedAt: now},
		{Version: "nightly-ffffffff", PublishedAt: now.Add(-time.Hour)},
		{Version: "nightly-abcdef01", PublishedAt: now},
	}
	for _, test := range []struct {
		after, through string
		want           []string
		complete       bool
	}{
		{"nightly-ffffffff", "nightly-abcdef01", []string{"nightly-abcdef01"}, true},
		{"nightly-00000000", "nightly-abcdef01", []string{"nightly-ffffffff", "nightly-abcdef01"}, false},
		{"nightly-abcdef01", "nightly-abcdef01", nil, true},
		{"nightly-1234abcd", "nightly-abcdef01", nil, false},
		{"nightly-ffffffff", "nightly-00000000", nil, false},
		{"", "nightly-abcdef01", nil, false},
		{"nightly-ffffffff", "v1.0.0", nil, false},
	} {
		got := NightlyBetween(releases, test.after, test.through)
		var versions []string
		for _, release := range got.Releases {
			versions = append(versions, release.Version)
		}
		if !slices.Equal(versions, test.want) || got.Complete != test.complete {
			t.Fatalf("%s through %s = %+v, want %v complete=%v", test.after, test.through, got, test.want, test.complete)
		}
	}
	if releases[0].Version != "nightly-1234abcd" {
		t.Fatal("range sorting changed the catalog")
	}
}

func TestNightlyBetweenEqualPublicationBounds(t *testing.T) {
	published := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	releases := []Release{
		{ID: 30, Version: "nightly-33333333", PublishedAt: published},
		{ID: 20, Version: "nightly-22222222", PublishedAt: published},
		{ID: 10, Version: "nightly-ffffffff", PublishedAt: published},
		{ID: 20, Version: "nightly-11111111", PublishedAt: published},
	}
	for _, test := range []struct {
		after, through string
		want           []string
		complete       bool
	}{
		{"nightly-ffffffff", "nightly-22222222", []string{"nightly-11111111", "nightly-22222222"}, true},
		{"nightly-11111111", "nightly-22222222", []string{"nightly-22222222"}, true},
		{"nightly-22222222", "nightly-11111111", nil, false},
		{"nightly-11111111", "nightly-11111111", nil, true},
		{"nightly-00000000", "nightly-22222222", []string{"nightly-ffffffff", "nightly-11111111", "nightly-22222222"}, false},
	} {
		t.Run(test.after+" through "+test.through, func(t *testing.T) {
			got := NightlyBetween(releases, test.after, test.through)
			var versions []string
			for _, release := range got.Releases {
				versions = append(versions, release.Version)
			}
			if !slices.Equal(versions, test.want) || got.Complete != test.complete {
				t.Fatalf("range %+v, want %v complete=%v", got, test.want, test.complete)
			}
		})
	}
	if got := resultFor("nightly-ffffffff", releases); got.Latest != "nightly-33333333" {
		t.Fatalf("latest equal-time nightly = %q", got.Latest)
	}
	if got := resultFor("nightly-33333333", releases); got.Latest != "" {
		t.Fatalf("current equal-time nightly offered %q", got.Latest)
	}
}

func TestUnlistedNightlyWaitsOutTheCheckInterval(t *testing.T) {
	dir := t.TempDir()
	var calls atomic.Int32
	server := releaseServer(t, &calls, "v1.0.0")
	defer server.Close()
	defer swapReleasesURL(server.URL)()

	for range 2 {
		result, err := Check(context.Background(), dir, "nightly-ffffffff")
		if err != nil || result.Latest != "" {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("calls=%d, want the second check answered from the catalog the first one wrote", calls.Load())
	}
	if _, err := Check(context.Background(), dir, "nightly-eeeeeeee"); err != nil || calls.Load() != 2 {
		t.Fatalf("err=%v calls=%d, want a fetch for a newly installed nightly", err, calls.Load())
	}
}
