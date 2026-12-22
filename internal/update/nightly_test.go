package update

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNightlySelection(t *testing.T) {
	for _, version := range []string{"nightly-12345678", "nightly-abcdef01"} {
		if VersionWithin(version, "v0.1.0", "") || VersionWithin(version, "", "v99.0.0") {
			t.Fatalf("nightly %q matched a bounded feed message", version)
		}
		if !IsRelease(version) || !IsNightly(version) {
			t.Fatalf("release %q rejected", version)
		}
	}
	for _, version := range []string{"nightly-ABCDEF01", "nightly-1234567", "nightly-123456789", "vnightly-12345678"} {
		if IsRelease(version) || IsNightly(version) {
			t.Fatalf("invalid nightly %q accepted", version)
		}
	}
	now := time.Now()
	releases := []Release{{Version: "v1.0.0"}, {Version: "nightly-abcdef01", PublishedAt: now}, {Version: "nightly-12345678", PublishedAt: now.Add(-time.Hour)}}
	for _, test := range []struct{ current, channel, want string }{
		{"v0.9.0", "", "v1.0.0"},
		{"v1.0.0", "", ""},
		{"v1.0.0", "nightly", "nightly-abcdef01"},
		{"nightly-12345678", "", "nightly-abcdef01"},
		{"nightly-ffffffff", "", ""},
		{"nightly-ffffffff", "nightly", "nightly-abcdef01"},
		{"nightly-abcdef01", "", ""},
		{"nightly-abcdef01", "stable", "v1.0.0"},
	} {
		result := resultForChannel(test.current, releases, test.channel)
		if result.Latest != test.want {
			t.Errorf("%s / %s got %q want %q", test.current, test.channel, result.Latest, test.want)
		}
	}
	releases[2].PublishedAt = now
	if got := resultFor("nightly-12345678", releases); got.Latest != "nightly-abcdef01" {
		t.Fatalf("equal publish time did not use tag tie-break %+v", got)
	}
}

func TestFetchReleasePagesAnd304(t *testing.T) {
	var calls []string
	var callsMu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsMu.Lock()
		calls = append(calls, r.URL.Path)
		callsMu.Unlock()
		etag := `"page-one"`
		if r.URL.Path == "/page2" {
			etag = `"page-two"`
		}
		if r.URL.Path == "/" {
			w.Header().Set("Link", `</page2>; rel="next"`)
		}
		if got := r.Header.Get("If-None-Match"); got != "" {
			if got != etag {
				t.Errorf("%s received ETag %q, want %q", r.URL.Path, got, etag)
			}
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		if r.URL.Path == "/" {
			fmt.Fprint(w, `[
    {"tag_name":"nightly-abcdef01","prerelease":true,"author":{"login":"github-actions[bot]"},"html_url":"https://github.com/wainmann/agent-manager/releases/tag/nightly-abcdef01","published_at":"2026-12-01T00:00:00Z"},
    {"tag_name":"nightly-ffffffff","prerelease":true,"author":{"login":"other"},"html_url":"https://github.com/foreign"},
    {"tag_name":"nightly-00000000","prerelease":true,"draft":true,"author":{"login":"github-actions[bot]"},"html_url":"https://github.com/draft"},
    {"tag_name":"nightly-11111111","prerelease":false,"author":{"login":"github-actions[bot]"},"html_url":"https://github.com/not-prerelease"},
    {"tag_name":"nightly-22222222","prerelease":true,"author":{"login":"github-actions[bot]"},"html_url":"https://evil.example/"},
    {"tag_name":"v9.0.0","prerelease":true,"html_url":"https://github.com/prerelease"}
   ]`)
			return
		}
		fmt.Fprint(w, `[{"tag_name":"v1.0.0","html_url":"https://github.com/stable"}]`)
	}))
	defer server.Close()
	defer swapReleasesURL(server.URL)()
	dir := t.TempDir()
	result, err := Refresh(context.Background(), dir, "v0.9.0")
	if err != nil || result.Latest != "v1.0.0" || len(result.Releases) != 1 {
		t.Fatalf("stable %+v %v", result, err)
	}
	result, err = Refresh(context.Background(), dir, "nightly-abcdef01")
	if err != nil || result.Latest != "" || len(result.Releases) != 1 {
		t.Fatalf("nightly %+v %v", result, err)
	}
	callsMu.Lock()
	defer callsMu.Unlock()
	if strings.Join(calls, ",") != "/,/page2,/,/page2" {
		t.Fatalf("requests %v", calls)
	}
}

func TestFetchReleasePaginationBounds(t *testing.T) {
	for _, test := range []struct {
		name, link string
		pages      int
		wantErr    bool
	}{
		{"foreign host", `<https://evil.example/releases>; rel="next"`, 1, true},
		{"scheme downgrade", `<http://evil.example/releases>; rel="next"`, 1, true},
		{"bad link", `bad; rel="next"`, 1, true},
		{"page cap", `</>; rel="next"`, maxReleasePages, false},
		{"catalog limit", `</>; rel="next"`, 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Link", test.link)
				if test.name == "catalog limit" {
					raw := make([]githubRelease, 0, maxReleases+5)
					for index := range maxReleases {
						raw = append(raw, githubRelease{TagName: fmt.Sprintf("v1.0.%d", index), HTMLURL: "https://github.com/stable"})
					}
					for index := range 5 {
						item := githubRelease{TagName: fmt.Sprintf("nightly-%08x", index), HTMLURL: "https://github.com/nightly", Prerelease: true}
						item.Author.Login = "github-actions[bot]"
						raw = append(raw, item)
					}
					json.NewEncoder(w).Encode(raw)
				} else {
					fmt.Fprint(w, `[]`)
				}
			}))
			defer server.Close()
			defer swapReleasesURL(server.URL)()
			_, _, err := fetchReleases(context.Background(), nil, requestBudget)
			if (err != nil) != test.wantErr || int(calls.Load()) != test.pages {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestUnlistedNightlyChronology(t *testing.T) {
	now := time.Now()
	releases := []Release{{Version: "v1.0.0"}, {Version: "nightly-abcdef01", PublishedAt: now}}
	for _, test := range []struct {
		current, channel, latest string
		chronology               Chronology
	}{
		{"nightly-ffffffff", "", "", ChronologyUnknown},
		{"nightly-ffffffff", "nightly", "nightly-abcdef01", ChronologyUnknown},
		{"nightly-abcdef01", "", "", ChronologyKnown},
		{"v1.0.0", "nightly", "nightly-abcdef01", ChronologyKnown},
	} {
		got := resultForChannel(test.current, releases, test.channel)
		if got.Latest != test.latest || got.Chronology != test.chronology {
			t.Errorf("%s / %q = %q %v, want %q %v", test.current, test.channel, got.Latest, got.Chronology, test.latest, test.chronology)
		}
	}
	if got := resultFor("nightly-ffffffff", releases[:1]); got.Latest != "" || got.Chronology != ChronologyKnown {
		t.Fatalf("a catalog without nightlies = %+v", got)
	}
}
