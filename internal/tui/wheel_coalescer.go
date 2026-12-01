package tui

import (
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

// scrollByMsg is a burst of vertical wheel events folded into one message:
// wheelUps is the net count of MouseWheelUp events (negative for down).
type scrollByMsg struct{ wheelUps int }

// WheelCoalescer bounds how often trackpad scrolling costs a frame.
//
// Bubbletea runs Update and renders a full frame for every message it lets
// through, and a trackpad flick with momentum delivers wheel events far faster
// than anyone sees frames -- each one paying for a frame nobody will see, on a
// single event loop that also has to keep up with input. Installed as a program
// filter, the coalescer lets the first wheel event of a burst straight through
// and folds the ones arriving within the interval after it into a pending count,
// delivered as one scrollByMsg when the interval ends. The movement is the same;
// the frames are bounded by the interval.
type WheelCoalescer struct {
	interval time.Duration

	mu      sync.Mutex
	last    time.Time // when a wheel event was last let through
	pending int       // folded MouseWheelUp count, net of MouseWheelDown
	armed   bool

	send  func(tea.Msg)
	now   func() time.Time
	after func(time.Duration, func())
}

func NewWheelCoalescer(interval time.Duration) *WheelCoalescer {
	return &WheelCoalescer{
		interval: interval,
		now:      time.Now,
		after:    func(d time.Duration, f func()) { time.AfterFunc(d, f) },
	}
}

// Bind gives the coalescer a way to deliver folded scrolls -- the program's Send,
// which only exists once the program has been created with the filter installed.
func (c *WheelCoalescer) Bind(send func(tea.Msg)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.send = send
}

// Filter is a tea.WithFilter function. It runs on the program's event loop.
func (c *WheelCoalescer) Filter(_ tea.Model, msg tea.Msg) tea.Msg {
	w, ok := msg.(tea.MouseWheelMsg)
	if !ok || (w.Button != tea.MouseWheelUp && w.Button != tea.MouseWheelDown) {
		return msg
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.send == nil {
		return msg
	}
	now := c.now()
	if !c.armed && now.Sub(c.last) >= c.interval {
		c.last = now
		return msg
	}

	if w.Button == tea.MouseWheelUp {
		c.pending++
	} else {
		c.pending--
	}
	if !c.armed {
		c.armed = true
		c.after(c.interval-now.Sub(c.last), c.flush)
	}

	return nil
}

func (c *WheelCoalescer) flush() {
	c.mu.Lock()
	n, send := c.pending, c.send
	c.pending, c.armed, c.last = 0, false, c.now()
	c.mu.Unlock()

	if n != 0 {
		send(scrollByMsg{wheelUps: n})
	}
}
