package data

import (
	"errors"
	"reflect"
	"time"

	graphql "github.com/cli/shurcooL-graphql"
)

const (
	// stampBatch is the most IDs one nodes() lookup accepts: 100 stamps cost 1
	// point.
	stampBatch = 100
	// fullBatch bounds a full-row re-read. Measured: 50 cost 2 points; 100 in
	// one query timed out at GitHub (502 after ~11s) -- the same row fields the
	// search already reads 50 at a time.
	fullBatch = 50
)

// PullRequestStamp is the part of a PR's row data that tells whether the row
// needs re-reading: updatedAt moves with nearly every change (commits, comments,
// reviews, labels, title), and the rest are the row's fields that change
// without moving it -- checks finishing, mergeability, the merge queue.
type PullRequestStamp struct {
	Id               string `graphql:"id"`
	UpdatedAt        time.Time
	State            string
	Mergeable        string
	ReviewDecision   string
	IsInMergeQueue   bool
	MergeStateStatus MergeStateStatus `graphql:"mergeStateStatus"`
	Commits          LastCommitStatus `graphql:"commits(last: 1)"`
}

// StampOf is the stamp of row data already held, to compare with a fresh one.
func StampOf(pr PullRequestData) PullRequestStamp {
	return PullRequestStamp{
		Id: pr.Id, UpdatedAt: pr.UpdatedAt, State: pr.State, Mergeable: pr.Mergeable,
		ReviewDecision: pr.ReviewDecision, IsInMergeQueue: pr.IsInMergeQueue,
		MergeStateStatus: pr.MergeStateStatus, Commits: pr.Commits,
	}
}

// FetchPullRequestStamps reads the stamps of the given PRs by node ID: 1 point
// per 100, against 2 per 50 for full rows, so the list is checked cheaply and
// only the rows whose stamp moved are re-read. PRs that no longer resolve are
// absent from the result.
func FetchPullRequestStamps(ids []string) (map[string]PullRequestStamp, error) {
	if client == nil {
		return nil, errors.New("no GraphQL client")
	}

	out := make(map[string]PullRequestStamp, len(ids))
	for start := 0; start < len(ids); start += stampBatch {
		var q struct {
			Nodes []struct {
				PullRequest PullRequestStamp `graphql:"... on PullRequest"`
			} `graphql:"nodes(ids: $ids)"`
		}
		if err := client.Query("StampPullRequests", &q, map[string]any{"ids": nodeIDs(ids, start, stampBatch)}); err != nil {
			return nil, err
		}
		for _, n := range q.Nodes {
			if n.PullRequest.Id != "" {
				out[n.PullRequest.Id] = n.PullRequest
			}
		}
	}

	return out, nil
}

func nodeIDs(ids []string, start, size int) []graphql.ID {
	end := min(start+size, len(ids))
	out := make([]graphql.ID, 0, end-start)
	for _, id := range ids[start:end] {
		out = append(out, graphql.ID(id))
	}

	return out
}

// FetchPullRequestsByID re-reads the given PRs by node ID: the same row data
// the search returns, for the PRs already on screen, without a search. It is
// how the list is kept current between searches -- 60 PRs cost 2 points, the
// same as one search, but it covers every tab, and nothing is
// re-searched to find out that nothing changed. See FetchPullRequestStamps for
// finding which rows to re-read.
//
// PRs that no longer resolve (deleted, or access lost) are absent from the
// result.
func FetchPullRequestsByID(ids []string) (map[string]PullRequestData, error) {
	if client == nil {
		return nil, errors.New("no GraphQL client")
	}

	out := make(map[string]PullRequestData, len(ids))
	for start := 0; start < len(ids); start += fullBatch {
		batch := nodeIDs(ids, start, fullBatch)
		var q struct {
			Nodes []struct {
				PullRequest PullRequestData `graphql:"... on PullRequest"`
			} `graphql:"nodes(ids: $ids)"`
		}
		if err := client.Query("WatchPullRequests", &q, map[string]any{"ids": batch}); err != nil {
			return nil, err
		}
		for _, n := range q.Nodes {
			if n.PullRequest.Id != "" {
				out[n.PullRequest.Id] = n.PullRequest
			}
		}
	}

	return out, nil
}

// ChangedStamps lists, in the order of ids, the PRs whose fresh stamp differs
// from the one held. A PR with no fresh stamp isn't counted as changed: a lookup
// that came back short leaves the row as it was.
func ChangedStamps(ids []string, held, fresh map[string]PullRequestStamp) []string {
	var out []string
	for _, id := range ids {
		f, ok := fresh[id]
		if ok && !reflect.DeepEqual(f, held[id]) {
			out = append(out, id)
		}
	}

	return out
}
