package table

import (
	"fmt"
	"testing"
	"time"

	"charm.land/bubbles/v2/viewport"
	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/require"

	"github.com/dlvhdr/gh-dash/v4/internal/config"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/constants"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/context"
	"github.com/dlvhdr/gh-dash/v4/internal/tui/theme"
)

func testCtx(t *testing.T) *context.ProgramContext {
	t.Helper()
	cfg, err := config.ParseConfig(config.Location{
		ConfigFlag:       "../../../config/testdata/test-config.yml",
		SkipGlobalConfig: true,
	})
	require.NoError(t, err)
	ctx := &context.ProgramContext{Config: &cfg}
	ctx.Theme = theme.ParseTheme(ctx.Config)
	ctx.Styles = context.InitStyles(ctx.Theme)

	return ctx
}

func intp(n int) *int    { return &n }
func boolp(b bool) *bool { return &b }

func testColumns() []Column {
	return []Column{
		{Title: "#", Width: intp(7)},
		{Title: "Title", Grow: boolp(true)},
		{Title: "Age", Width: intp(5)},
	}
}

func testRows(n int, tag string) []Row {
	rows := make([]Row, n)
	for i := range n {
		rows[i] = Row{fmt.Sprintf("#%d", 100+i), fmt.Sprintf("%s title %d\nsecond line %d", tag, i, i), fmt.Sprintf("%dh", i)}
	}

	return rows
}

func newTable(ctx *context.ProgramContext, dims constants.Dimensions, cols []Column, rows []Row) Model {
	now := time.Now()
	m := NewModel(*ctx, dims, now, now, cols, nil, "item", nil, "", false)
	m.SetRows(rows)

	return m
}

// fromScratch renders the same rows, columns and scroll state with no history,
// which is what the incremental render has to match exactly.
func fromScratch(ctx *context.ProgramContext, m Model) string {
	cols := append([]Column(nil), m.Columns...)
	rows := append([]Row(nil), m.Rows...)
	fresh := newTable(ctx, m.dimensions, cols, rows)
	fresh.RestoreScroll(m.ScrollState())

	return fresh.View()
}

// Rendering is cached per row and only what changed is re-rendered. Whatever the
// cache skips, the screen must be byte-for-byte what a full render produces --
// faster must never mean stale.
func TestIncrementalRender_MatchesAFullRender(t *testing.T) {
	ctx := testCtx(t)
	dims := constants.Dimensions{Width: 70, Height: 15}
	m := newTable(ctx, dims, testColumns(), testRows(12, "a"))

	check := func(what string) {
		t.Helper()
		require.Equal(t, fromScratch(ctx, m), m.View(), what)
	}
	check("initial")

	for range 3 {
		m.NextItem()
	}
	check("after moving the cursor")

	rows := testRows(12, "a")
	rows[5][1] = "changed title\nsecond line"
	rows[3][2] = "9d"
	m.SetRows(rows)
	check("after changing two rows' cells, one of them selected")

	m.SetRows(testRows(12, "a")[:12])
	check("after reverting them")

	m.SetDimensions(constants.Dimensions{Width: 55, Height: 15})
	m.SyncViewPortContent() // as section.UpdateProgramContext does after resizing
	check("after a resize")

	for range 9 {
		m.NextItem()
	}
	check("after scrolling past a page")

	m.SetRows(testRows(6, "a"))
	check("after the list shrank under the cursor")

	m.SetRows(testRows(20, "b"))
	check("after the list grew with all-new content")

	m.PrevItem()
	m.SetCurrItem(14)
	check("after a jump")

	m.Columns[2].Hidden = boolp(true)
	m.SyncViewPortContent()
	check("after hiding a column")
}

// oldPipeline is how the rows reached the screen before only visible rows were
// assembled: every rendered row joined into one string, handed to a bubbles
// viewport, scrolled to the window's first line, then padded to width. It is
// kept here as the reference the visible-only view must match exactly.
func oldPipeline(m Model) string {
	top, _ := m.ScrollState()
	w, h := m.dimensions.Width, m.dimensions.Height
	vp := viewport.New(viewport.WithWidth(w), viewport.WithHeight(h))
	vp.SetContent(lipgloss.JoinVertical(lipgloss.Left, m.rendered...))
	vp.SetYOffset(top * m.rowsViewport.ListItemHeight)

	return lipgloss.NewStyle().Width(w).MaxWidth(w).Render(vp.View())
}

// Only the visible rows are assembled for the screen -- joining and re-measuring
// all of them on every cursor move made a scroll event cost O(rows). Whatever the
// shortcut, the screen must be byte-for-byte what the old full pipeline produced:
// at the end of the list (where the viewport clamps its offset when the height
// isn't a multiple of the row height), with rows wider than the viewport, and
// after the list shrinks or grows.
func TestVisibleRowsView_MatchesTheFullPipeline(t *testing.T) {
	ctx := testCtx(t)
	for _, h := range []int{15, 16, 17, 40} {
		m := newTable(ctx, constants.Dimensions{Width: 70, Height: h}, testColumns(), testRows(30, "a"))
		check := func(what string) {
			t.Helper()
			require.Equal(t, oldPipeline(m), m.renderBody(), "height %d: %s", h, what)
		}
		check("at the top")
		for range 12 {
			m.NextItem()
		}
		check("scrolled past a page")
		m.LastItem()
		check("at the end of the list")
		m.SetRows(testRows(8, "b"))
		check("after shrinking under the window")
		m.SetRows(testRows(45, "c"))
		m.SetCurrItem(30)
		check("after growing and jumping")
		m.SetDimensions(constants.Dimensions{Width: 40, Height: h})
		m.SyncViewPortContent()
		check("narrower than the rows")
	}
}
