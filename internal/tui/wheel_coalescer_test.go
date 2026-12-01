package tui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

type fakeTimers struct {
	now   time.Time
	armed []func()
	sent  []tea.Msg
}

func newTestCoalescer(ft *fakeTimers) *WheelCoalescer {
	c := NewWheelCoalescer(33 * time.Millisecond)
	c.now = func() time.Time { return ft.now }
	c.after = func(_ time.Duration, f func()) { ft.armed = append(ft.armed, f) }
	c.Bind(func(m tea.Msg) { ft.sent = append(ft.sent, m) })

	return c
}

var (
	wheelUp   = tea.MouseWheelMsg{X: 20, Y: 20, Button: tea.MouseWheelUp}
	wheelDown = tea.MouseWheelMsg{X: 20, Y: 20, Button: tea.MouseWheelDown}
)

// A trackpad flick delivers wheel events far faster than anyone sees frames,
// and every message bubbletea lets through is a full Update and frame. The first
// event of a burst goes straight through; the rest within the interval are
// folded into one message carrying the net movement.
func TestWheelCoalescer_FoldsABurstIntoOneMessagePerInterval(t *testing.T) {
	ft := &fakeTimers{now: time.Unix(1000, 0)}
	c := newTestCoalescer(ft)

	require.Equal(t, wheelUp, c.Filter(nil, wheelUp), "the first event of a burst is not delayed")

	for range 5 {
		ft.now = ft.now.Add(5 * time.Millisecond)
		require.Nil(t, c.Filter(nil, wheelUp), "events inside the interval are folded, not rendered")
	}
	ft.now = ft.now.Add(2 * time.Millisecond)
	require.Nil(t, c.Filter(nil, wheelDown))
	require.Len(t, ft.armed, 1, "one timer for the whole burst, not one per event")

	ft.now = ft.now.Add(10 * time.Millisecond)
	ft.armed[0]()
	require.Equal(t, []tea.Msg{scrollByMsg{wheelUps: 4}}, ft.sent, "5 up, 1 down: a net 4 in one message")

	ft.now = ft.now.Add(40 * time.Millisecond)
	require.Equal(t, wheelDown, c.Filter(nil, wheelDown), "after a quiet interval, events pass through again")
}

func TestWheelCoalescer_SendsNothingWhenTheBurstCancelsOut(t *testing.T) {
	ft := &fakeTimers{now: time.Unix(1000, 0)}
	c := newTestCoalescer(ft)
	c.Filter(nil, wheelUp)
	ft.now = ft.now.Add(time.Millisecond)
	c.Filter(nil, wheelUp)
	c.Filter(nil, wheelDown)
	ft.armed[0]()
	require.Empty(t, ft.sent)
}

func TestWheelCoalescer_LeavesOtherMessagesAlone(t *testing.T) {
	ft := &fakeTimers{now: time.Unix(1000, 0)}
	c := newTestCoalescer(ft)
	key := tea.KeyPressMsg{Text: "j"}
	sideways := tea.MouseWheelMsg{X: 1, Y: 1, Button: tea.MouseWheelLeft}

	require.Equal(t, key, c.Filter(nil, key))
	c.Filter(nil, wheelUp)
	require.Equal(t, sideways, c.Filter(nil, sideways), "only vertical wheel events are folded")
}

// The folded message must move the selection exactly as the individual wheel
// events would have.
func TestScrollByMsg_MovesLikeTheWheelEventsItReplaces(t *testing.T) {
	stepwise := perfModel(t, 30, 30, 1)
	for range 4 {
		stepwise = step(stepwise, wheelUp)
	}
	folded := perfModel(t, 30, 30, 1)
	folded = step(folded, scrollByMsg{wheelUps: 4})

	require.Equal(t, selectedNumber(stepwise), selectedNumber(folded))
	require.Equal(t, selectedScreenLine(t, stepwise), selectedScreenLine(t, folded))
	require.True(t, folded.settleArmed, "the folded scroll still defers the per-row work until it settles")

	folded = step(folded, scrollByMsg{wheelUps: -2})
	stepwise = step(step(stepwise, wheelDown), wheelDown)
	require.Equal(t, selectedNumber(stepwise), selectedNumber(folded), "negative folds scroll the other way")
}
