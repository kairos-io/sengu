package switcher

import (
	"context"
	"image"
	"sync"
	"time"
)

// Snapshots keeps the last picture of each window, in memory only, and
// takes new ones: at once when a switcher session begins (CaptureNow), and
// (unless OpenOnly) after a focus or workspace change, at most once per
// debounce. A picture
// goes when its window closes or leaves the list.
//
// The switcher's own panel must never be in a picture. The daemon tells
// Snapshots when the panel is on screen (PanelShown, PanelHidden): no
// capture starts while it is shown or for Grace after it hides (the
// compositor may still draw it), and a picture that was finished after the
// panel showed is dropped, since the panel may be in it.
//
// It is safe for concurrent use.
type Snapshots struct {
	// Settle is how long a focus or workspace change waits before its
	// capture, so the new window has drawn and a hidden panel is gone.
	Settle time.Duration
	// Grace is how long after PanelHidden the panel may still be drawn.
	Grace time.Duration
	// Timeout bounds one capture.
	Timeout time.Duration
	// Now and After are the clock and the timers (tests replace them).
	Now   func() time.Time
	After func(time.Duration, func())
	// OnPicture, when set, is called (on a capture's goroutine, no lock
	// held) after a picture of id was stored.
	OnPicture func(id string)
	// OpenOnly takes pictures only when a session begins (CaptureNow),
	// never after a focus or workspace change. It is for a desktop that
	// pictures any window live (COSMIC): there the capture at open is
	// enough, and one on each focus change would render every window
	// offscreen each time. Set it before the first Event.
	OpenOnly bool

	capture  func(ctx context.Context, ids []string) <-chan Picture
	debounce time.Duration

	mu       sync.Mutex
	ids      []string
	alive    map[string]bool
	pics     map[string]Picture
	last     time.Time // the last capture's start
	pending  bool      // a debounced capture is scheduled
	wanted   bool      // a change came while the panel was up
	shown    bool
	hiddenAt time.Time
	shownAt  []time.Time // when the panel showed, recent first-to-last
}

// NewSnapshots takes pictures with capture (which pictures the windows it
// can of ids, and closes its channel when done), on a focus or workspace
// change at most once per debounce.
func NewSnapshots(capture func(ctx context.Context, ids []string) <-chan Picture, debounce time.Duration) *Snapshots {
	return &Snapshots{
		Settle:   300 * time.Millisecond,
		Grace:    250 * time.Millisecond,
		Timeout:  10 * time.Second,
		Now:      time.Now,
		After:    func(d time.Duration, f func()) { time.AfterFunc(d, f) },
		capture:  capture,
		debounce: debounce,
		alive:    map[string]bool{},
		pics:     map[string]Picture{},
	}
}

// SetWindows is the window list: captures ask for these windows, and the
// pictures of windows not in it go.
func (s *Snapshots) SetWindows(ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids = append(s.ids[:0:0], ids...)
	clear(s.alive)
	for _, id := range ids {
		s.alive[id] = true
	}
	for id := range s.pics {
		if !s.alive[id] {
			delete(s.pics, id)
		}
	}
}

// Event takes a desktop change: a close drops the window's picture, a focus
// or workspace change schedules a capture.
func (s *Snapshots) Event(e Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch e.Kind {
	case EvClose:
		delete(s.alive, e.Window.ID)
		delete(s.pics, e.Window.ID)
		for i, id := range s.ids {
			if id == e.Window.ID {
				s.ids = append(s.ids[:i:i], s.ids[i+1:]...)
				break
			}
		}
	case EvFocus, EvWorkspace:
		if !s.OpenOnly {
			s.schedule()
		}
	}
}

// schedule arms the debounced capture, unless one is armed. s.mu is held.
func (s *Snapshots) schedule() {
	if s.pending {
		return
	}
	s.pending = true
	d := s.Settle
	if !s.last.IsZero() {
		if wait := s.last.Add(s.debounce).Sub(s.Now()); wait > d {
			d = wait
		}
	}
	s.After(d, s.fire)
}

func (s *Snapshots) fire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = false
	if s.blocked() {
		s.wanted = true
		return
	}
	s.start()
}

// blocked reports whether the panel is, or may still be, on screen. s.mu
// is held.
func (s *Snapshots) blocked() bool {
	return s.shown || (!s.hiddenAt.IsZero() && s.Now().Before(s.hiddenAt.Add(s.Grace)))
}

// CaptureNow takes pictures at once (a session begins, before its panel
// shows), unless the panel is or may still be on screen.
func (s *Snapshots) CaptureNow() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.blocked() {
		return
	}
	s.start()
}

// start runs one capture. s.mu is held.
func (s *Snapshots) start() {
	if len(s.ids) == 0 || s.capture == nil {
		return
	}
	began := s.Now()
	s.last = began
	ids := append([]string(nil), s.ids...)
	ctx, cancel := context.WithTimeout(context.Background(), s.Timeout)
	ch := s.capture(ctx, ids)
	go func() {
		defer cancel()
		for p := range ch {
			if s.put(p, began) && s.OnPicture != nil {
				s.OnPicture(p.WindowID)
			}
		}
	}()
}

// put stores p, taken by a capture that began at began, unless its window
// is gone, a newer picture is stored, or the panel showed while it was
// taken.
func (s *Snapshots) put(p Picture, began time.Time) bool {
	if p.WindowID == "" || p.Img == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive[p.WindowID] {
		return false
	}
	for _, at := range s.shownAt {
		if !at.Before(began) && !p.At.Before(at) {
			return false
		}
	}
	if old, ok := s.pics[p.WindowID]; ok && old.At.After(p.At) {
		return false
	}
	s.pics[p.WindowID] = p
	return true
}

// PanelShown: the switcher's panel is (about to be) on screen.
func (s *Snapshots) PanelShown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shown {
		return
	}
	s.shown = true
	now := s.Now()
	// Only shows within a capture's lifetime can matter.
	keep := s.shownAt[:0]
	for _, at := range s.shownAt {
		if now.Sub(at) < 2*s.Timeout {
			keep = append(keep, at)
		}
	}
	s.shownAt = append(keep, now)
}

// PanelHidden: the panel was taken off screen. A change that came while it
// was up takes its capture once the panel is surely gone.
func (s *Snapshots) PanelHidden() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.shown {
		return
	}
	s.shown = false
	s.hiddenAt = s.Now()
	if s.wanted {
		s.wanted = false
		s.schedule()
	}
}

// Get is the last picture of the window with this ID.
func (s *Snapshots) Get(id string) (image.Image, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pics[id]
	return p.Img, ok
}
