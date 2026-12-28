package tui

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dlvhdr/gh-dash/v4/internal/config"
	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/prssection"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/section"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/constants"
)

func watchModel(t *testing.T) Model {
	t.Helper()
	m := perfModel(t, 20, 20)
	for _, s := range m.prSections() {
		for i := range s.Prs {
			s.Prs[i].Primary.Id = fmt.Sprintf("PR_%d", s.Prs[i].Primary.Number)
		}
	}

	return m
}

func listedFresh(m Model) map[string]data.PullRequestData {
	out := map[string]data.PullRequestData{}
	for _, s := range m.prSections() {
		for _, r := range s.Prs {
			out[r.Primary.Id] = *r.Primary
		}
	}

	return out
}

// The periodic refresh used to rebuild every tab from a fresh search -- spinners,
// a full repaint and a search per tab, every minute. Between searches it now
// only re-reads the listed PRs, and a re-read that finds nothing new leaves the
// screen exactly as it was.
func TestIntervalRefresh_ReReadsTheListedPRsInsteadOfRebuilding(t *testing.T) {
	m := watchModel(t)
	m.lastPRSearch = time.Now()
	sections := append([]section.Section(nil), m.prs...)
	frame := m.View().Content

	next, cmd := m.Update(intervalRefresh(time.Now()))
	m = next.(Model)
	require.NotNil(t, cmd)
	require.True(t, m.watchInFlight, "a by-ID re-read is in flight")
	require.Equal(t, sections, m.prs, "no section was rebuilt")
	require.Equal(t, frame, m.View().Content, "nothing on screen moved for the tick")

	m = step(m, prsWatchedMsg{fresh: listedFresh(m)})
	require.False(t, m.watchInFlight)
	require.Equal(t, frame, m.View().Content, "an unchanged re-read changes nothing")

	fresh := listedFresh(m)
	curr := m.getCurrSection().(interface{ WatchIDs() []string }).WatchIDs()[0]
	p := fresh[curr]
	p.Title = "a title the watch brought in"
	fresh[curr] = p
	m = step(m, prsWatchedMsg{fresh: fresh})
	require.Contains(t, m.View().Content, "a title the watch brought in")
}

func TestIntervalRefresh_SearchesAgainOnlyOnTheSlowerCadence(t *testing.T) {
	m := watchModel(t)
	m.lastPRSearch = time.Now().Add(-time.Duration(m.ctx.Config.Defaults.EffectiveSearchSeconds()+1) * time.Second)
	sections := append([]section.Section(nil), m.prs...)

	next, _ := m.Update(intervalRefresh(time.Now()))
	m = next.(Model)
	require.WithinDuration(t, time.Now(), m.lastPRSearch, time.Second, "the search ran")
	require.False(t, m.watchInFlight, "a search tick doesn't also re-read by ID")
	require.Equal(t, sections, m.prs, "the search is quiet: sections aren't rebuilt")
}

func newPR(id, repo string, created time.Time) data.NewPullRequest {
	p := data.NewPullRequest{Id: id, CreatedAt: created}
	p.Repository.NameWithOwner = repo

	return p
}

func sectionIDs(ss []*prssection.Model) []int {
	var out []int
	for _, s := range ss {
		out = append(out, s.Id)
	}

	return out
}

// A PR the operator opens shows up in the viewer's newest PRs, read in the same
// query as the stamps; it re-searches only the tabs it could belong in, a bounded
// number of times, and nothing else does.
func TestNewPRSections_ReSearchOnlyForNewPRsInScope(t *testing.T) {
	m := watchModel(t)
	tabs := m.prSections()
	tabs[1].SearchValue = "org:acme is:open author:@me"
	tabs[2].SearchValue = "repo:other/tool is:open author:@me"
	m.firstPRSearch = time.Now().Add(-time.Hour)
	listed := tabs[1].WatchIDs()[0]

	require.Empty(t, m.newPRSections([]data.NewPullRequest{
		newPR(listed, "acme/monorepo", time.Now()),                       // already listed
		newPR("OLD", "acme/monorepo", time.Now().Add(-2*time.Hour)),      // predates the first search
		newPR("ELSEWHERE", "someone/else", time.Now().Add(-time.Minute)), // in no tab's scope
	}))

	fresh := []data.NewPullRequest{newPR("NEW", "acme/monorepo", time.Now())}
	require.Equal(t, []int{tabs[1].Id}, sectionIDs(m.newPRSections(fresh)), "only the tab it belongs in")
	require.Equal(t, []int{tabs[1].Id}, sectionIDs(m.newPRSections(fresh)), "one retry, for search-index lag")
	require.Empty(t, m.newPRSections(fresh), "then the periodic search can have it")

	require.Equal(t, []int{tabs[2].Id}, sectionIDs(m.newPRSections([]data.NewPullRequest{
		newPR("NEW2", "other/tool", time.Now()),
	})))
}

// A failed search (say, no token yet at login) never reaches its tab, which
// stays loading and empty; the watch skips loading tabs, so without this the
// list stayed blank until a restart. The next tick must fetch the tabs afresh.
func TestIntervalRefresh_RecoversFromAFailedSearch(t *testing.T) {
	m := watchModel(t)
	m.lastPRSearch = time.Now()
	sections := append([]section.Section(nil), m.prs...)

	m = step(m, constants.TaskFinishedMsg{
		SectionId:   0,
		SectionType: prssection.SectionType,
		TaskId:      "fetching_prs_0_x",
		Err:         errors.New("no token"),
	})
	require.True(t, m.prSearchFailed)

	next, _ := m.Update(intervalRefresh(time.Now()))
	m = next.(Model)
	require.False(t, m.prSearchFailed)
	require.False(t, m.watchInFlight, "a failed search isn't followed by a watch")
	require.NotEqual(t, sections, m.prs, "the tabs were rebuilt by a full fetch")

	// The fetch after that is the watch again.
	next, _ = m.Update(intervalRefresh(time.Now()))
	m = next.(Model)
	require.True(t, m.watchInFlight)
}

// Left open on a large inbox, the notifications view used to refetch every tab
// on each PR tick, which spent the whole hourly REST allowance.
func TestIntervalRefresh_NotificationsViewWaitsItsOwnInterval(t *testing.T) {
	m := watchModel(t)
	m.ctx.View = config.NotificationsView
	m.ctx.Config.Defaults.RefetchIntervalSeconds = 60
	recent := time.Now().Add(-time.Minute)
	m.lastNotificationsFetch = recent

	next, cmd := m.Update(intervalRefresh(time.Now()))
	m = next.(Model)
	require.NotNil(t, cmd, "the tick is re-armed")
	require.Equal(t, recent, m.lastNotificationsFetch, "nothing was fetched yet")

	m.lastNotificationsFetch = time.Now().Add(-notificationsRefreshInterval)
	next, _ = m.Update(intervalRefresh(time.Now()))
	m = next.(Model)
	require.Less(t, time.Since(m.lastNotificationsFetch), time.Minute, "refreshed once due")
}
