package tui

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/components/section"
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
