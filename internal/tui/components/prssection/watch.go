package prssection

import (
	"reflect"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prrow"
)

// Keeping the list current without re-searching it.
//
// The periodic refresh used to rebuild every section from scratch: a search per
// tab, a recently-merged search per tab, merge-queue lookups, a spinner, a full
// rebuild and the selected row's enrichment thrown away -- every minute, whether
// anything had changed or not. Now:
//
//   - each tick checks the PRs already listed, across every tab, with one cheap
//     by-ID stamp read (1 point per 50), and re-reads in full only the PRs whose
//     stamp moved (the UI's watchPRs; data.FetchWatch). ApplyWatch
//     patches just those rows; a tick where nothing changed changes nothing on
//     screen.
//   - an open PR that merges moves into the recently-merged block; merged rows
//     leave it when they age past showMergedFor, locally, without a query.
//   - searching -- the only way to find PRs not yet listed -- runs on a slower
//     cadence, quietly (Rediscover), and the merged rows already held are kept
//     across it, so a search that comes back short (as it did in GitHub's search
//     incidents) no longer empties the block.

// mergedWindow is how long merged PRs stay listed, or 0 when they aren't shown.
func (m *Model) mergedWindow() time.Duration {
	if m.Ctx == nil || m.Ctx.HideMergedPRs {
		return 0
	}

	return m.Ctx.Config.Defaults.ResolveMergedWindow(m.Config.ShowMergedFor)
}

// WatchIDs are the node IDs of the PRs this section lists.
func (m *Model) WatchIDs() []string {
	ids := make([]string, 0, len(m.Prs))
	for _, r := range m.Prs {
		if r.Primary != nil && r.Primary.Id != "" {
			ids = append(ids, r.Primary.Id)
		}
	}

	return ids
}

// ApplyWatch brings the listed rows up to date with fresh, by-ID data and ages
// out merged rows past the window, and reports whether anything on screen
// changed. A row is only replaced when its data differs, and only a replaced row
// loses its enrichment (so the preview re-reads it); PRs missing from fresh are
// left as they were.
func (m *Model) ApplyWatch(fresh map[string]data.PullRequestData, now time.Time) bool {
	changed := false
	rows := make([]prrow.Data, 0, len(m.Prs))
	for _, r := range m.Prs {
		if r.Primary != nil {
			if f, ok := fresh[r.Primary.Id]; ok && !reflect.DeepEqual(f, *r.Primary) {
				r = prrow.Data{Primary: &f}
				changed = true
			}
		}
		rows = append(rows, r)
	}

	// Only a section searching open PRs has a merged block to maintain; any other
	// filter lists merged PRs on its own terms.
	if strings.Contains(m.GetFilters(), "is:open") {
		var open, merged []prrow.Data
		since := now.Add(-m.mergedWindow())
		for _, r := range rows {
			switch {
			case r.Primary == nil || r.Primary.State == "OPEN":
				open = append(open, r)
			case r.Primary.State == "MERGED" && m.mergedWindow() > 0 &&
				(r.Primary.MergedAt == nil || !r.Primary.MergedAt.Before(since)):
				merged = append(merged, r)
			}
		}
		sortRowsByMergedAtDesc(merged)
		rows = append(open, merged...)
		changed = changed || !sameOrder(rows, m.Prs)
	}

	if changed {
		m.replaceRows(rows)
	}

	return changed
}

// replaceRows swaps in a new row list, keeping the cursor on the PR it was on.
func (m *Model) replaceRows(rows []prrow.Data) {
	if r := m.GetCurrRow(); r != nil {
		m.SetPendingSelection(r.GetUrl())
	}
	m.Prs = rows
	m.rebuildRows()
	m.restoreSelection()
}

func sameOrder(a, b []prrow.Data) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Primary != b[i].Primary {
			return false
		}
	}

	return true
}

func sortRowsByMergedAtDesc(rows []prrow.Data) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i].Primary.MergedAt, rows[j].Primary.MergedAt
		if a == nil || b == nil {
			// Merged here moments ago (mergedAt not read back yet) sorts first.
			return a == nil && b != nil
		}

		return a.After(*b)
	})
}

// heldMerged copies the merged rows this section lists, to carry across a search.
func (m *Model) heldMerged() []data.PullRequestData {
	var out []data.PullRequestData
	for _, r := range m.Prs {
		if r.Primary != nil && r.Primary.State == "MERGED" {
			out = append(out, *r.Primary)
		}
	}

	return out
}

// withRecentMerged appends the recently-merged block to a search's open results:
// the merged PRs held from before and those the merged search found (fresher data
// wins), within the window, newest merge first.
func withRecentMerged(open, searched, held []data.PullRequestData, since time.Time) []data.PullRequestData {
	listed := make(map[string]bool, len(open))
	for _, pr := range open {
		listed[pr.Id] = true
	}
	byID := make(map[string]int)
	var merged []data.PullRequestData
	for _, pr := range append(append([]data.PullRequestData(nil), held...), searched...) {
		if pr.Id != "" && listed[pr.Id] {
			continue
		}
		if i, ok := byID[pr.Id]; ok && pr.Id != "" {
			merged[i] = pr
			continue
		}
		byID[pr.Id] = len(merged)
		merged = append(merged, pr)
	}
	merged = data.MergedSince(merged, since)
	data.SortByMergedAtDesc(merged)

	return append(open, merged...)
}

// SectionPullRequestsRediscoveredMsg carries a quiet periodic search's results.
type SectionPullRequestsRediscoveredMsg struct {
	SectionId  int
	Filters    string
	Prs        []data.PullRequestData
	TotalCount int
	// Found is how many PRs the section's own search returned, before the
	// merged block was added.
	Found int
	Err   error
}

// Rediscover re-runs the section's search in the background, without a spinner
// or a task, to find PRs that aren't listed yet. Its results are merged into the
// list by ApplyRediscovered, which changes the screen only if they differ.
// Nothing is done while a fetch is already in flight, or once more than one page
// has been loaded (a first-page search would drop the rest).
func (m *Model) Rediscover() tea.Cmd {
	if m == nil || m.IsLoading || m.pages > 1 || m.LastFetchTaskId == "" {
		return nil
	}
	filters := m.GetFilters()
	limit := m.Ctx.Config.Defaults.PrsLimit
	if m.Config.Limit != nil {
		limit = *m.Config.Limit
	}
	window := m.mergedWindow()
	held := m.heldMerged()
	id, defaults := m.Id, m.Ctx.Config.Defaults

	return func() tea.Msg {
		res, err := data.FetchPullRequests(filters, limit, nil)
		if err != nil {
			return SectionPullRequestsRediscoveredMsg{SectionId: id, Filters: filters, Err: err}
		}
		data.EnrichMergeQueueStatus(defaults, res.Prs)
		prs, found := res.Prs, len(res.Prs)
		if window > 0 {
			var searched []data.PullRequestData
			if mres, mErr := data.FetchPullRequests(data.MergedQuery(filters), limit, nil); mErr == nil {
				searched = mres.Prs
			}
			prs = withRecentMerged(prs, searched, held, time.Now().Add(-window))
		}

		return SectionPullRequestsRediscoveredMsg{
			SectionId: id, Filters: filters, Prs: prs, TotalCount: res.TotalCount, Found: found,
		}
	}
}

// ApplyRediscovered merges a quiet search's results into the list. Rows whose
// data is unchanged keep their row (and enrichment); the screen changes only if
// the list did. Results for a filter that has since changed are ignored, and so
// is a search that found nothing while open PRs are listed (see below).
func (m *Model) ApplyRediscovered(msg SectionPullRequestsRediscoveredMsg) bool {
	if msg.Err != nil || m.IsLoading || msg.Filters != m.GetFilters() {
		return false
	}
	// GitHub's search has been seen answering with nothing during incidents. The
	// rows listed are kept current by the watch (it drops PRs that close), so a
	// search that suddenly finds none while open ones are listed is that, not an
	// emptied list; keep the rows until a search finds something.
	if msg.Found == 0 {
		for _, r := range m.Prs {
			if r.Primary != nil && r.Primary.State != "MERGED" {
				return false
			}
		}
	}
	held := make(map[string]prrow.Data, len(m.Prs))
	for _, r := range m.Prs {
		if r.Primary != nil {
			held[r.Primary.Id] = r
		}
	}
	rows := make([]prrow.Data, 0, len(msg.Prs))
	for _, pr := range msg.Prs {
		if r, ok := held[pr.Id]; ok && reflect.DeepEqual(*r.Primary, pr) {
			rows = append(rows, r)
			continue
		}
		rows = append(rows, prrow.Data{Primary: &pr})
	}
	m.TotalCount = msg.TotalCount
	if sameOrder(rows, m.Prs) {
		return false
	}
	m.replaceRows(rows)
	m.UpdateTotalItemsCount(m.TotalCount)

	return true
}

// ListsNewPRsIn reports whether a PR the viewer just opened in repo (owner/name)
// could belong in this section, so a new PR re-searches only the tabs it might
// appear in. Only sections of the viewer's own PRs (author:@me) qualify -- the
// viewer's newest PRs say nothing about anyone else's -- and when the filter
// scopes by org: or repo:, the repo must fall inside one of them (GitHub ORs
// repeated qualifiers). Anything finer (labels, dates) is left to the search.
func (m *Model) ListsNewPRsIn(repo string) bool {
	repo = strings.ToLower(repo)
	mine, scoped, inScope := false, false, false
	for _, tok := range strings.Fields(strings.ToLower(m.GetFilters())) {
		switch {
		case tok == "author:@me":
			mine = true
		case strings.HasPrefix(tok, "org:"):
			scoped = true
			inScope = inScope || strings.HasPrefix(repo, strings.TrimPrefix(tok, "org:")+"/")
		case strings.HasPrefix(tok, "repo:"):
			scoped = true
			inScope = inScope || repo == strings.TrimPrefix(tok, "repo:")
		}
	}

	return mine && (!scoped || inScope)
}
