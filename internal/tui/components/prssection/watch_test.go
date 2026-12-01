package prssection

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prrow"
)

func watchSection(t *testing.T, n int) *Model {
	t.Helper()
	m := rowsTestSection(t, n)
	m.Config.ShowMergedFor = "24h"
	for i := range m.Prs {
		m.Prs[i].Primary.Id = fmt.Sprintf("PR_%d", m.Prs[i].Primary.Number)
		m.Prs[i].IsEnriched = true
	}
	m.rebuildRows()

	return m
}

// fresh is what a by-ID read would return for the section's rows right now.
func freshOf(m *Model) map[string]data.PullRequestData {
	out := map[string]data.PullRequestData{}
	for _, r := range m.Prs {
		out[r.Primary.Id] = *r.Primary
	}

	return out
}

func numbers(m *Model) []int {
	var out []int
	for _, r := range m.Prs {
		out = append(out, r.Primary.Number)
	}

	return out
}

func TestApplyWatch_NothingChangedChangesNothing(t *testing.T) {
	m := watchSection(t, 6)
	m.Table.SetCurrItem(3)
	before := append([]prrow.Data(nil), m.Prs...)
	view := m.Table.View()

	require.False(t, m.ApplyWatch(freshOf(m), time.Now()))
	require.Equal(t, before, m.Prs, "same rows, same enrichment")
	require.Equal(t, view, m.Table.View())
	require.Equal(t, 3, m.Table.GetCurrItem())
}

func TestApplyWatch_PatchesOnlyTheChangedRow(t *testing.T) {
	m := watchSection(t, 6)
	m.Table.SetCurrItem(4)
	fresh := freshOf(m)
	p := fresh["PR_502"]
	p.Title, p.ReviewDecision = "renamed", "APPROVED"
	fresh["PR_502"] = p

	require.True(t, m.ApplyWatch(fresh, time.Now()))
	require.Equal(t, "renamed", m.Prs[2].Primary.Title)
	require.False(t, m.Prs[2].IsEnriched, "a changed PR is re-read when previewed")
	for _, i := range []int{0, 1, 3, 4, 5} {
		require.True(t, m.Prs[i].IsEnriched, "unchanged rows keep their enrichment")
	}
	require.Equal(t, 4, m.Table.GetCurrItem())
	require.Contains(t, m.Table.View(), "renamed")
}

func TestApplyWatch_AMergeMovesTheRowIntoTheMergedBlock(t *testing.T) {
	m := watchSection(t, 5)
	now := time.Now()
	earlier := now.Add(-3 * time.Hour)
	// One PR already in the merged block.
	m.Prs[4].Primary.State, m.Prs[4].Primary.MergedAt = "MERGED", &earlier
	m.rebuildRows()
	m.Table.SetCurrItem(1)

	fresh := freshOf(m)
	p := fresh["PR_501"]
	justNow := now.Add(-time.Minute)
	p.State, p.MergedAt = "MERGED", &justNow
	fresh["PR_501"] = p

	require.True(t, m.ApplyWatch(fresh, now))
	require.Equal(t, []int{500, 502, 503, 501, 504}, numbers(m), "newest merge first, after the open PRs")
	require.Equal(t, 501, m.GetCurrRow().(*prrow.Data).GetNumber(), "the cursor follows the PR")
}

func TestApplyWatch_DropsClosedAndExpiredRows(t *testing.T) {
	m := watchSection(t, 4)
	now := time.Now()
	old := now.Add(-25 * time.Hour)
	m.Prs[3].Primary.State, m.Prs[3].Primary.MergedAt = "MERGED", &old
	fresh := freshOf(m)
	p := fresh["PR_501"]
	p.State = "CLOSED"
	fresh["PR_501"] = p

	require.True(t, m.ApplyWatch(fresh, now))
	require.Equal(t, []int{500, 502}, numbers(m))
}

func TestApplyWatch_AgesOutMergedRowsWithoutAQuery(t *testing.T) {
	m := watchSection(t, 3)
	at := time.Now().Add(-23 * time.Hour)
	m.Prs[2].Primary.State, m.Prs[2].Primary.MergedAt = "MERGED", &at
	m.rebuildRows()

	require.False(t, m.ApplyWatch(nil, time.Now()), "still inside the window")
	require.True(t, m.ApplyWatch(nil, time.Now().Add(2*time.Hour)), "past it")
	require.Equal(t, []int{500, 501}, numbers(m))
}

func TestWithRecentMerged_KeepsHeldMergesWhenTheSearchComesBackShort(t *testing.T) {
	now := time.Now()
	at := func(h int) *time.Time { t := now.Add(-time.Duration(h) * time.Hour); return &t }
	open := []data.PullRequestData{{Id: "A", State: "OPEN"}}
	held := []data.PullRequestData{
		{Id: "M1", State: "MERGED", MergedAt: at(5), Title: "held"},
		{Id: "M2", State: "MERGED", MergedAt: at(30)}, // aged out
	}
	searched := []data.PullRequestData{
		{Id: "M1", State: "MERGED", MergedAt: at(5), Title: "fresh"},
		{Id: "M3", State: "MERGED", MergedAt: at(1)},
	}

	got := withRecentMerged(open, searched, held, now.Add(-24*time.Hour))
	var ids []string
	for _, p := range got {
		ids = append(ids, p.Id)
	}
	require.Equal(t, []string{"A", "M3", "M1"}, ids)
	require.Equal(t, "fresh", got[2].Title, "the search's copy wins over the held one")

	got = withRecentMerged(open, nil, held, now.Add(-24*time.Hour))
	require.Len(t, got, 2, "an empty merged search keeps the held merges")
}

func TestApplyRediscovered_OnlyChangesTheScreenWhenTheListChanged(t *testing.T) {
	m := watchSection(t, 4)
	m.LastFetchTaskId = "t"
	m.Table.SetCurrItem(2)
	var prs []data.PullRequestData
	for _, r := range m.Prs {
		prs = append(prs, *r.Primary)
	}
	msg := SectionPullRequestsRediscoveredMsg{SectionId: m.Id, Filters: m.GetFilters(), Prs: prs, TotalCount: 4, Found: 4}

	require.False(t, m.ApplyRediscovered(msg))
	require.True(t, m.Prs[0].IsEnriched)

	newPR := data.PullRequestData{Id: "PR_9", Number: 9, State: "OPEN", Url: "https://github.com/acme/monorepo/pull/9",
		Repository: data.Repository{NameWithOwner: "acme/monorepo"}, UpdatedAt: time.Now().Add(-time.Hour), CreatedAt: time.Now().Add(-time.Hour)}
	msg.Prs, msg.Found = append([]data.PullRequestData{newPR}, prs...), 5
	require.True(t, m.ApplyRediscovered(msg))
	require.Equal(t, []int{9, 500, 501, 502, 503}, numbers(m))
	require.True(t, m.Prs[1].IsEnriched, "rows already listed keep their enrichment")
	require.Equal(t, 502, m.GetCurrRow().(*prrow.Data).GetNumber())

	msg.Filters = "is:open author:someone-else"
	msg.Prs = prs
	require.False(t, m.ApplyRediscovered(msg), "results for a filter no longer applied are dropped")
}

// During GitHub search incidents an ordinary search came back empty and the tab
// painted "No PRs were found". A periodic search that finds nothing while open
// PRs are listed is ignored; the merged block it would still carry doesn't
// count as finding something.
func TestApplyRediscovered_IgnoresASearchThatSuddenlyFindsNothing(t *testing.T) {
	m := watchSection(t, 3)
	m.LastFetchTaskId = "t"
	at := time.Now().Add(-time.Hour)
	held := data.PullRequestData{Id: "M", Number: 77, State: "MERGED", MergedAt: &at, Url: "https://github.com/acme/monorepo/pull/77",
		Repository: data.Repository{NameWithOwner: "acme/monorepo"}, UpdatedAt: at, CreatedAt: at}
	msg := SectionPullRequestsRediscoveredMsg{SectionId: m.Id, Filters: m.GetFilters(), Prs: []data.PullRequestData{held}, Found: 0}

	require.False(t, m.ApplyRediscovered(msg))
	require.Equal(t, []int{500, 501, 502}, numbers(m))
}

func TestListsNewPRsIn_OnlyOwnPRTabsInScope(t *testing.T) {
	m := watchSection(t, 1)
	cases := []struct {
		filter, repo string
		want         bool
	}{
		{"org:acme is:open author:@me", "acme/monorepo", true},
		{"org:Acme is:open author:@me", "acme/monorepo", true},
		{"org:acme is:open author:@me", "acmecorp/x", false},
		{"repo:acme/monorepo is:open author:@me", "acme/monorepo", true},
		{"repo:acme/monorepo is:open author:@me", "acme/other", false},
		{"repo:acme/a repo:acme/b is:open author:@me", "acme/b", true},
		{"is:open author:@me", "anyone/anything", true},
		{"org:acme is:open review-requested:@me", "acme/monorepo", false},
	}
	for _, c := range cases {
		m.SearchValue = c.filter
		require.Equal(t, c.want, m.ListsNewPRsIn(c.repo), "%q in %q", c.repo, c.filter)
	}
}
