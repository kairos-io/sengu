// Package switcher holds the window model and the key state machine of the
// Sengu window switcher. It is pure Go: backends feed it windows and focus
// events, the daemon feeds it keys, and it answers with actions.
package switcher

import (
	"image"
	"sort"
	"time"
)

// Window is one top-level window as a desktop backend reports it. ID is
// unique across apps. Rect is in output-logical pixels.
type Window struct {
	ID         string
	AppID      string
	Title      string
	Workspace  string
	Output     string
	Focused    bool
	Minimized  bool
	Scratchpad bool
	Rect       image.Rectangle
}

// App is the windows of one app ID, most recent first.
type App struct {
	ID      string
	Windows []Window
}

type focusStamp struct {
	at  time.Time
	seq uint64
}

// Model keeps the window list and the focus history. It is not safe for
// concurrent use: the daemon owns it from one goroutine.
type Model struct {
	exclude map[string]bool
	windows []Window
	focus   map[string]focusStamp
	seq     uint64
}

// NewModel returns an empty model that never lists the given app IDs.
func NewModel(exclude []string) *Model {
	m := &Model{exclude: map[string]bool{}, focus: map[string]focusStamp{}}
	for _, id := range exclude {
		m.exclude[id] = true
	}
	return m
}

// SetWindows replaces the window list. ws is in the desktop's own order.
func (m *Model) SetWindows(ws []Window) {
	m.windows = m.windows[:0:0]
	for _, w := range ws {
		if !m.exclude[w.AppID] {
			m.windows = append(m.windows, w)
		}
	}
}

// Focused records that the window with this ID got focus at the given time.
func (m *Model) Focused(id string, at time.Time) {
	m.seq++
	m.focus[id] = focusStamp{at: at, seq: m.seq}
}

// before reports whether window a ranks before window b: the focused window
// first, then the most recently focused, then those never seen focused (the
// sort is stable, so those keep the desktop's order).
func (m *Model) before(a, b Window) bool {
	if a.Focused != b.Focused {
		return a.Focused
	}
	sa, oka := m.focus[a.ID]
	sb, okb := m.focus[b.ID]
	switch {
	case oka && okb:
		if !sa.at.Equal(sb.at) {
			return sa.at.After(sb.at)
		}
		return sa.seq > sb.seq
	case oka != okb:
		return oka
	}
	return false
}

// Apps returns the apps in most-recently-used order: the focused app first.
// Apps with no focus history follow, in the desktop's order of their first
// window. Inside an app the windows are most recent first.
func (m *Model) Apps() []App {
	var apps []App
	idx := map[string]int{}
	for _, w := range m.windows {
		i, ok := idx[w.AppID]
		if !ok {
			i = len(apps)
			idx[w.AppID] = i
			apps = append(apps, App{ID: w.AppID})
		}
		apps[i].Windows = append(apps[i].Windows, w)
	}
	for i := range apps {
		ws := apps[i].Windows
		sort.SliceStable(ws, func(a, b int) bool { return m.before(ws[a], ws[b]) })
	}
	sort.SliceStable(apps, func(a, b int) bool {
		return m.before(apps[a].Windows[0], apps[b].Windows[0])
	})
	return apps
}
