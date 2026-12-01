package data

import (
	"testing"
	"time"

	graphql "github.com/cli/shurcooL-graphql"
	"github.com/stretchr/testify/require"
)

func withRollup(pr PullRequestData, state string) PullRequestData {
	pr.Commits.Nodes = make([]struct {
		Commit struct {
			StatusCheckRollup struct{ State graphql.String }
		}
	}, 1)
	pr.Commits.Nodes[0].Commit.StatusCheckRollup.State = graphql.String(state)

	return pr
}

// Only rows whose stamp moved are re-read in full -- including the changes that
// don't move updatedAt: checks finishing, mergeability, the merge queue.
func TestChangedStamps_FlagsOnlyRowsThatMoved(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	base := withRollup(PullRequestData{UpdatedAt: at, State: "OPEN", Mergeable: "MERGEABLE"}, "PENDING")
	prs := map[string]PullRequestData{}
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		p := base
		p.Id = id
		prs[id] = p
	}
	held := map[string]PullRequestStamp{}
	for id, p := range prs {
		held[id] = StampOf(p)
	}
	fresh := map[string]PullRequestStamp{}
	for id, s := range held {
		fresh[id] = s
	}
	ids := []string{"a", "b", "c", "d", "e", "f", "gone"}
	require.Empty(t, ChangedStamps(ids, held, fresh), "nothing moved")

	b := fresh["b"]
	b.Commits = withRollup(prs["b"], "SUCCESS").Commits
	fresh["b"] = b
	c := fresh["c"]
	c.IsInMergeQueue = true
	fresh["c"] = c
	d := fresh["d"]
	d.UpdatedAt = at.Add(time.Minute)
	fresh["d"] = d
	e := fresh["e"]
	e.MergeStateStatus = "BLOCKED"
	fresh["e"] = e
	delete(fresh, "f") // didn't resolve this time

	require.Equal(t, []string{"b", "c", "d", "e"}, ChangedStamps(ids, held, fresh))
}
