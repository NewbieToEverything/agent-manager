package update

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestRefreshRevalidatesLaterReleasePages(t *testing.T) {
	var corrected atomic.Bool
	var secondPageCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/" {
			writer.Header().Set("ETag", `"first"`)
			writer.Header().Set("Link", `</page2>; rel="next"`)
			if request.Header.Get("If-None-Match") == `"first"` {
				writer.WriteHeader(http.StatusNotModified)
				return
			}
			fmt.Fprint(writer, `[]`)
			return
		}
		secondPageCalls.Add(1)
		text, etag := "Original", `"original"`
		if corrected.Load() {
			text, etag = "Corrected", `"corrected"`
			if got := request.Header.Get("If-None-Match"); got != `"original"` {
				t.Errorf("page two ETag = %q", got)
			}
		}
		writer.Header().Set("ETag", etag)
		fmt.Fprintf(writer, `[{"tag_name":"v1.0.0","html_url":"https://github.com/stable","body":"## What's Changed\n* fix(ui): %s"}]`, text)
	}))
	defer server.Close()
	defer swapReleasesURL(server.URL)()
	dir := t.TempDir()
	original, err := Refresh(context.Background(), dir, "v0.9.0")
	if err != nil || len(original.Releases) != 1 || original.Releases[0].Changes[0].Text != "Original" {
		t.Fatalf("initial catalog = %+v, %v", original, err)
	}
	corrected.Store(true)
	refreshed, err := Refresh(context.Background(), dir, "v0.9.0")
	if err != nil || len(refreshed.Releases) != 1 || refreshed.Releases[0].Changes[0].Text != "Corrected" || secondPageCalls.Load() != 2 {
		t.Fatalf("refreshed catalog = %+v, %v, page two requests = %d", refreshed, err, secondPageCalls.Load())
	}
	if cached := Cached(dir, "v0.9.0"); !reflect.DeepEqual(cached, refreshed) {
		t.Fatalf("persisted catalog = %+v, want %+v", cached, refreshed)
	}
}

// The server answers each page like GitHub: its own ETag, and the Link
// header on a 304 as on a 200. Every page's body stays the same across
// stages, so only the Link headers tell the client the page count changed.
func TestRefreshTracksReleasePageCount(t *testing.T) {
	var pageCount atomic.Int32
	var notModified atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		page := 1
		fmt.Sscanf(request.URL.Path, "/page%d", &page)
		if page > int(pageCount.Load()) {
			fmt.Fprint(writer, `[]`)
			return
		}
		etag := fmt.Sprintf(`"page-%d"`, page)
		writer.Header().Set("ETag", etag)
		if page < int(pageCount.Load()) {
			writer.Header().Set("Link", fmt.Sprintf(`</page%d>; rel="next"`, page+1))
		}
		if request.Header.Get("If-None-Match") == etag {
			notModified.Add(1)
			writer.WriteHeader(http.StatusNotModified)
			return
		}
		fmt.Fprintf(writer, `[{"tag_name":"v1.0.%d","html_url":"https://github.com/stable"}]`, page)
	}))
	defer server.Close()
	defer swapReleasesURL(server.URL + "/page1")()
	dir := t.TempDir()
	for _, stage := range []struct {
		name        string
		pages       int32
		want        []string
		notModified int32
	}{
		{"two pages", 2, []string{"v1.0.2", "v1.0.1"}, 0},
		{"a third page appears", 3, []string{"v1.0.3", "v1.0.2", "v1.0.1"}, 2},
		{"the third page goes away", 2, []string{"v1.0.2", "v1.0.1"}, 2},
		{"page one loses its next link on a 304", 1, []string{"v1.0.1"}, 1},
	} {
		pageCount.Store(stage.pages)
		notModified.Store(0)
		result, err := Refresh(context.Background(), dir, "v1.0.0")
		if got := releaseVersions(result.Releases); err != nil || !reflect.DeepEqual(got, stage.want) {
			t.Fatalf("%s: releases = %v, %v, want %v", stage.name, got, err, stage.want)
		}
		if got := releaseVersions(Cached(dir, "v1.0.0").Releases); !reflect.DeepEqual(got, stage.want) {
			t.Fatalf("%s: persisted releases = %v, want %v", stage.name, got, stage.want)
		}
		if notModified.Load() != stage.notModified {
			t.Fatalf("%s: %d pages revalidated unchanged, want %d", stage.name, notModified.Load(), stage.notModified)
		}
	}
}

func TestReleasePageFailureKeepsCompleteCatalog(t *testing.T) {
	for _, failure := range []string{"HTTP failure", "invalid JSON", "foreign next link"} {
		t.Run(failure, func(t *testing.T) {
			var fail atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if request.URL.Path == "/" {
					writer.Header().Set("Link", `</page2>; rel="next"`)
					version := "v1.0.1"
					if fail.Load() {
						version = "v1.0.2"
					}
					fmt.Fprintf(writer, `[{"tag_name":%q,"html_url":"https://github.com/stable"}]`, version)
					return
				}
				if fail.Load() {
					switch failure {
					case "HTTP failure":
						writer.WriteHeader(http.StatusInternalServerError)
					case "invalid JSON":
						fmt.Fprint(writer, `[invalid`)
					case "foreign next link":
						writer.Header().Set("Link", `<https://evil.example/releases>; rel="next"`)
						fmt.Fprint(writer, `[]`)
					}
					return
				}
				fmt.Fprint(writer, `[{"tag_name":"v1.0.0","html_url":"https://github.com/stable"}]`)
			}))
			defer server.Close()
			defer swapReleasesURL(server.URL)()
			dir := t.TempDir()
			original, err := Refresh(context.Background(), dir, "v0.9.0")
			testenv.Must(t, err)
			path := filepath.Join(dir, cacheFile)
			before, err := os.ReadFile(path)
			testenv.Must(t, err)
			fail.Store(true)
			result, err := Refresh(context.Background(), dir, "v0.9.0")
			if err == nil || !reflect.DeepEqual(result, original) {
				t.Fatalf("failed refresh = %+v, %v, want previous %+v", result, err, original)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("failed refresh changed complete cache, %v", err)
			}
		})
	}
}

func TestPreviousCatalogFormatIsRefetched(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		if got := request.Header.Get("If-None-Match"); got != "" {
			t.Errorf("old format sent ETag %q", got)
		}
		fmt.Fprint(writer, `[{"tag_name":"v1.0.0","html_url":"https://github.com/stable","body":"## What's Changed\n* fix(ui): Refetched"}]`)
	}))
	defer server.Close()
	defer swapReleasesURL(server.URL)()
	dir := t.TempDir()
	seedFile(t, dir, cacheFile, fmt.Sprintf(`{"parser":4,"checked_at":%q,"etag":"old-aggregate","releases":[{"version":"v1.0.0","url":"https://github.com/stable","changes":[{"kind":"fix","text":"Old"}]}]}`, time.Now().Format(time.RFC3339Nano)))
	if cached := Cached(dir, "v0.9.0"); cached.Releases[0].Changes[0].Text != "Old" {
		t.Fatalf("old format first paint = %+v", cached)
	}
	result, err := Check(context.Background(), dir, "v0.9.0")
	if err != nil || calls.Load() != 1 || result.Releases[0].Changes[0].Text != "Refetched" {
		t.Fatalf("old format refresh = %+v, %v, requests = %d", result, err, calls.Load())
	}
}

func TestPagedCatalogKeepsPreviousReaderShape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("ETag", `"page"`)
		fmt.Fprint(writer, `[{"tag_name":"nightly-1234abcd","html_url":"https://github.com/nightly","prerelease":true,"author":{"login":"github-actions[bot]"}},{"tag_name":"v1.0.0","html_url":"https://github.com/stable","body":"## What's Changed\n* fix(ui): Shared notes"}]`)
	}))
	defer server.Close()
	defer swapReleasesURL(server.URL)()
	dir := t.TempDir()
	if _, err := Refresh(context.Background(), dir, "v0.9.0"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, cacheFile))
	testenv.Must(t, err)
	var previous struct {
		CheckedAt time.Time `json:"checked_at"`
		Parser    int       `json:"parser"`
		ETag      string    `json:"etag"`
		Releases  []struct {
			Version string `json:"version"`
			Changes []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"changes"`
		} `json:"releases"`
	}
	testenv.Must(t, json.Unmarshal(data, &previous))
	if previous.Parser <= 4 || previous.ETag != "" || len(previous.Releases) != 2 || previous.Releases[0].Version != "v1.0.0" || previous.Releases[0].Changes[0].Text != "Shared notes" {
		t.Fatalf("previous reader catalog = %+v", previous)
	}
}

func TestNightlyCapLineMarksTruncatedChanges(t *testing.T) {
	const nightly = `"tag_name":"nightly-1234abcd","prerelease":true,"author":{"login":"github-actions[bot]"},"html_url":"https://github.com/wainmann/agent-manager/releases/tag/nightly-1234abcd"`
	for _, test := range []struct {
		name, body string
		truncated  bool
	}{
		{"cap line", `## Changes\n\n* fix(ui): Keep it\n\nShowing the latest 100 first-parent commits.\n\n**Full Changelog**: x`, true},
		{"body from before the cap line", `## Changes\n\n* fix(ui): Keep it\n\n**Full Changelog**: x`, false},
		{"commit subject quoting the cap line", `## Changes\n\n* docs: Showing the latest 100 first-parent commits.\n\n**Full Changelog**: x`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var raw []githubRelease
			testenv.Must(t, json.Unmarshal([]byte(`[{`+nightly+`,"body":"`+test.body+`"}]`), &raw))
			releases := parseReleasePage(raw)
			if len(releases) != 1 || releases[0].ChangesTruncated != test.truncated {
				t.Fatalf("releases = %+v, want truncated=%v", releases, test.truncated)
			}
		})
	}
}
