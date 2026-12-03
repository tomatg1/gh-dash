package prrow

import (
	"testing"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/compat"
	"github.com/stretchr/testify/require"

	"github.com/dlvhdr/gh-dash/v4/internal/config"
	"github.com/dlvhdr/gh-dash/v4/internal/data"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/constants"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/context"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/theme"
)

// An approved, CI-green PR that conflicts with its base drew the same green open
// icon as one ready to merge; the state icon now says whether it can merge.
func TestRenderState_SaysWhetherAnOpenPRCanMerge(t *testing.T) {
	cfg, err := config.ParseConfig(config.Location{
		ConfigFlag: "../../../config/testdata/test-config.yml", SkipGlobalConfig: true,
	})
	require.NoError(t, err)
	ctx := &context.ProgramContext{Config: &cfg}
	ctx.Theme = theme.ParseTheme(ctx.Config)
	ctx.Styles = context.InitStyles(ctx.Theme)

	icon := func(c compat.AdaptiveColor, glyph string) string {
		return lipgloss.NewStyle().Foreground(c).Render(glyph)
	}
	cases := []struct {
		name string
		pr   data.PullRequestData
		want string
	}{
		{"conflicts", data.PullRequestData{State: "OPEN", Mergeable: "CONFLICTING", MergeStateStatus: "DIRTY", ReviewDecision: "APPROVED"},
			icon(ctx.Theme.ErrorText, constants.ConflictIcon)},
		{"conflicts, merge state not yet computed", data.PullRequestData{State: "OPEN", Mergeable: "CONFLICTING", MergeStateStatus: "UNKNOWN"},
			icon(ctx.Theme.ErrorText, constants.ConflictIcon)},
		{"behind", data.PullRequestData{State: "OPEN", Mergeable: "MERGEABLE", MergeStateStatus: "BEHIND"},
			icon(ctx.Theme.WarningText, constants.BehindIcon)},
		{"blocked", data.PullRequestData{State: "OPEN", Mergeable: "MERGEABLE", MergeStateStatus: "BLOCKED"},
			icon(ctx.Theme.WarningText, constants.BlockedIcon)},
		{"not computed yet", data.PullRequestData{State: "OPEN", Mergeable: "UNKNOWN", MergeStateStatus: "UNKNOWN"},
			icon(ctx.Theme.FaintText, constants.OpenIcon)},
		{"ready", data.PullRequestData{State: "OPEN", Mergeable: "MERGEABLE", MergeStateStatus: "CLEAN"},
			icon(ctx.Styles.Colors.OpenPR, constants.OpenIcon)},
		{"ready, optional checks failing", data.PullRequestData{State: "OPEN", Mergeable: "MERGEABLE", MergeStateStatus: "UNSTABLE"},
			icon(ctx.Styles.Colors.OpenPR, constants.OpenIcon)},
		{"draft stays a draft", data.PullRequestData{State: "OPEN", IsDraft: true, MergeStateStatus: "DIRTY"},
			icon(ctx.Theme.FaintText, constants.DraftIcon)},
		{"queued stays queued", data.PullRequestData{State: "OPEN", IsInMergeQueue: true, MergeStateStatus: "BLOCKED"},
			icon(ctx.Theme.WarningText, constants.MergeQueueIcon)},
	}
	for _, c := range cases {
		pr := &PullRequest{Ctx: ctx, Data: &Data{Primary: &c.pr}}
		require.Equal(t, c.want, pr.renderState(), c.name)
	}
}
