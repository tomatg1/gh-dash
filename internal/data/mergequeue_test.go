package data

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The recently-merged search keeps the section's scope but asks for merged PRs
// newest-updated first, with no merged:>= date qualifier: during GitHub's
// 2026-10-22 search incident that qualifier returned nothing while plain
// is:merged search still worked. The tab's own sort token is dropped so the
// sort:updated gh-dash appends takes effect -- sorted by creation, a PR opened
// weeks ago and merged today could fall outside the result limit.
func TestMergedQuery(t *testing.T) {
	require.Equal(t, "org:X is:merged author:@me created:>=2026-07-13",
		MergedQuery("org:X is:open author:@me created:>=2026-07-13 sort:created-desc"),
		"is:open becomes is:merged, the sort token goes, the scope stays")

	require.Equal(t, "repo:o/r author:@me is:merged",
		MergedQuery("repo:o/r author:@me"),
		"without is:open, is:merged is appended")

	require.NotContains(t, MergedQuery("repo:o/r is:open sort:updated-asc"), "merged:",
		"no date qualifier: the window is applied to mergedAt instead")
}

// MergedSince applies the window that the search no longer does.
func TestMergedSince(t *testing.T) {
	since := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	at := func(h int) *time.Time { v := since.Add(time.Duration(h) * time.Hour); return &v }
	prs := []PullRequestData{
		{Number: 1, MergedAt: at(3)},  // inside
		{Number: 2, MergedAt: at(-1)}, // before the window
		{Number: 3, MergedAt: nil},    // not merged
		{Number: 4, MergedAt: at(0)},  // exactly at the boundary: inside
		{Number: 5, MergedAt: at(20)}, // inside
	}

	var got []int
	for _, pr := range MergedSince(prs, since) {
		got = append(got, pr.Number)
	}
	require.Equal(t, []int{1, 4, 5}, got, "only PRs merged at or after the start of the window, order kept")
	require.Empty(t, MergedSince(nil, since))
}

// A fresh start must list every merge in the window, not the first page of
// them: 117 merges in 24h used to show as 50 until the instance had watched the
// rest happen. Paging stops at the first page that ends before the window,
// since the search is newest-updated first and a PR merges no later than its
// last update.
func TestPageRecentlyMerged(t *testing.T) {
	now := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	since := now.Add(-24 * time.Hour)
	// pr n was merged and last updated n hours ago.
	pr := func(n int) PullRequestData {
		at := now.Add(-time.Duration(n) * time.Hour)
		return PullRequestData{Number: n, MergedAt: &at, UpdatedAt: at}
	}
	pages := func(perPage, total int) (func(*PageInfo) (PullRequestsResponse, error), *int) {
		calls := 0
		return func(after *PageInfo) (PullRequestsResponse, error) {
			calls++
			start := 0
			if after != nil {
				fmt.Sscan(after.EndCursor, &start)
			}
			var res PullRequestsResponse
			for n := start; n < min(start+perPage, total); n++ {
				res.Prs = append(res.Prs, pr(n))
			}
			res.PageInfo = PageInfo{HasNextPage: start+perPage < total, EndCursor: fmt.Sprint(start + perPage)}
			return res, nil
		}, &calls
	}

	fetch, calls := pages(10, 100)
	got, err := pageRecentlyMerged(fetch, since, 50)
	require.NoError(t, err)
	require.Len(t, got, 25, "hours 0..24 are inside the window, across three pages")
	require.Equal(t, 0, got[0].Number, "newest merge first")
	require.Equal(t, 3, *calls, "the page ending at hour 29 is the last one read")

	fetch, calls = pages(10, 100)
	got, _ = pageRecentlyMerged(fetch, since, 2)
	require.Len(t, got, 20, "the page cap bounds the read")
	require.Equal(t, 2, *calls)

	fetch, calls = pages(50, 12)
	got, _ = pageRecentlyMerged(fetch, since, 50)
	require.Len(t, got, 12, "the last page ends the read")
	require.Equal(t, 1, *calls)

	failing := func(after *PageInfo) (PullRequestsResponse, error) {
		if after != nil {
			return PullRequestsResponse{}, errors.New("502")
		}
		return PullRequestsResponse{Prs: []PullRequestData{pr(1), pr(2)}, PageInfo: PageInfo{HasNextPage: true}}, nil
	}
	got, err = pageRecentlyMerged(failing, since, 50)
	require.Error(t, err)
	require.Len(t, got, 2, "a failed page keeps what was already read")
}
