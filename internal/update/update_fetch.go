package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// releasePage is one cached page of the releases list. Each page has its own
// ETag, so a 304 on one page says nothing about the pages after it.
type releasePage struct {
	URL      string    `json:"url"`
	ETag     string    `json:"etag,omitempty"`
	Releases []Release `json:"releases,omitempty"`
}

func fetchReleases(ctx context.Context, cached []releasePage, budget time.Duration) ([]Release, []releasePage, error) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	firstURL, err := url.Parse(releasesURL)
	if err != nil {
		return nil, nil, err
	}
	previous := make(map[string]releasePage, len(cached))
	for _, page := range cached {
		previous[page.URL] = page
	}
	nextURL := releasesURL
	var pages []releasePage
	var releases []Release
	seen := make(map[string]bool)
	stableCount, nightlyCount := 0, 0
	for pageNumber := 0; pageNumber < maxReleasePages && nextURL != ""; pageNumber++ {
		page, next, err := fetchReleasePage(ctx, nextURL, firstURL, previous[nextURL])
		if err != nil {
			return nil, nil, err
		}
		pages = append(pages, page)
		for _, release := range page.Releases {
			if seen[release.Version] {
				continue
			}
			if IsNightly(release.Version) {
				if nightlyCount == maxReleases {
					continue
				}
				nightlyCount++
			} else {
				if stableCount == maxReleases {
					continue
				}
				stableCount++
			}
			releases = append(releases, release)
			seen[release.Version] = true
		}
		if stableCount == maxReleases && nightlyCount >= 5 {
			break
		}
		nextURL = next
	}
	sort.SliceStable(releases, func(i, j int) bool {
		left, right := releases[i], releases[j]
		if IsNightly(left.Version) != IsNightly(right.Version) {
			return !IsNightly(left.Version)
		}
		if IsNightly(left.Version) {
			return compareNightlies(left, right) > 0
		}
		return Newer(left.Version, right.Version)
	})
	return releases, pages, nil
}

// fetchReleasePage revalidates one page and reads its next link from every
// response, a 304 included, so a list that shrank or grew is followed as it is now.
func fetchReleasePage(ctx context.Context, target string, firstURL *url.URL, cached releasePage) (releasePage, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return releasePage{}, "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if cached.ETag != "" {
		req.Header.Set("If-None-Match", cached.ETag)
	}
	resp, err := sameHostClient(req).Do(req)
	if err != nil {
		return releasePage{}, "", err
	}
	defer resp.Body.Close()

	var page releasePage
	switch resp.StatusCode {
	case http.StatusNotModified:
		if cached.ETag == "" {
			return releasePage{}, "", fmt.Errorf("update: github returned 304 for an uncached releases page")
		}
		page = cached
	case http.StatusOK:
		var raw []githubRelease
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxPayload)).Decode(&raw); err != nil {
			return releasePage{}, "", err
		}
		page = releasePage{URL: target, ETag: resp.Header.Get("ETag"), Releases: parseReleasePage(raw)}
	default:
		return releasePage{}, "", fmt.Errorf("update: github returned %s", resp.Status)
	}
	next, err := nextReleasePage(resp.Header.Values("Link"), firstURL)
	if err != nil {
		return releasePage{}, "", err
	}
	return page, next, nil
}

func parseReleasePage(raw []githubRelease) []Release {
	var releases []Release
	for _, item := range raw {
		if item.Draft || !safeReleaseURL(item.HTMLURL) {
			continue
		}
		if IsNightly(item.TagName) {
			if !item.Prerelease || item.Author.Login != "github-actions[bot]" {
				continue
			}
			changes, total := extractChanges(strings.ReplaceAll(item.Body, "## Changes", changesHeading))
			releases = append(releases, Release{
				ID: item.ID, Version: item.TagName, URL: item.HTMLURL, PublishedAt: item.PublishedAt,
				Headline: "Nightly " + strings.TrimPrefix(item.TagName, "nightly-"),
				Changes:  changes, TotalChanges: total,
				ChangesTruncated: changesTruncated(item.Body),
			})
		} else {
			if _, ok := parseVersion(item.TagName); !ok || item.Prerelease {
				continue
			}
			changes, total := extractChanges(item.Body)
			headline, summary := extractLead(item.Body, item.TagName)
			releases = append(releases, Release{
				ID: item.ID, Version: item.TagName, URL: item.HTMLURL, PublishedAt: item.PublishedAt,
				Headline: headline, Summary: summary, Highlights: extractHighlights(item.Body, item.TagName),
				Thanks: extractThanks(item.Body), Changes: changes, TotalChanges: total,
			})
		}
	}
	return releases
}

// nightlyCapLine is the line the nightly workflow writes under a change list it cut short.
const nightlyCapLine = "Showing the latest 100 first-parent commits."

func changesTruncated(body string) bool {
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == nightlyCapLine {
			return true
		}
	}
	return false
}

func nextReleasePage(headers []string, first *url.URL) (string, error) {
	for _, header := range headers {
		for _, link := range strings.Split(header, ",") {
			parts := strings.Split(link, ";")
			for _, parameter := range parts[1:] {
				if strings.TrimSpace(parameter) != `rel="next"` {
					continue
				}
				target := strings.TrimSpace(parts[0])
				if !strings.HasPrefix(target, "<") || !strings.HasSuffix(target, ">") {
					return "", fmt.Errorf("update: invalid next releases URL")
				}
				next, err := url.Parse(target[1 : len(target)-1])
				if err != nil {
					return "", err
				}
				next = first.ResolveReference(next)
				if next.Host != first.Host || next.Scheme != first.Scheme || next.User != nil {
					return "", fmt.Errorf("update: refusing next releases URL outside the API host")
				}
				return next.String(), nil
			}
		}
	}
	return "", nil
}
