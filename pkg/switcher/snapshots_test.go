package switcher

import (
	"context"
	"image"
	"sort"
	"sync"
	"testing"
	"time"
)

// snapClock is a hand-moved clock with timers that run when it passes
// their due time.
type snapClock struct {
	mu     sync.Mutex
	t      time.Time
	timers []snapTimer
}

type snapTimer struct {
	due time.Time
	f   func()
}

func newSnapClock() *snapClock { return &snapClock{t: time.Unix(1000, 0)} }

func (c *snapClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *snapClock) after(d time.Duration, f func()) {
	c.mu.Lock()
	c.timers = append(c.timers, snapTimer{c.t.Add(d), f})
	c.mu.Unlock()
}

// advance moves the clock by d, running each timer at its due time.
func (c *snapClock) advance(d time.Duration) {
	c.mu.Lock()
	end := c.t.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		sort.SliceStable(c.timers, func(i, j int) bool { return c.timers[i].due.Before(c.timers[j].due) })
		if len(c.timers) == 0 || c.timers[0].due.After(end) {
			c.t = end
			c.mu.Unlock()
			return
		}
		next := c.timers[0]
		c.timers = c.timers[1:]
		c.t = next.due
		c.mu.Unlock()
		next.f()
	}
}

// snapCapture is a capture that answers at once with one picture per ID,
// taken "now" on the clock, unless hold is set.
type snapCapture struct {
	mu    sync.Mutex
	clk   *snapClock
	calls [][]string
	at    []time.Time
	// hold, when set, is where the pictures go: the test sends them.
	hold chan Picture
}

func (s *snapCapture) capture(ctx context.Context, ids []string) <-chan Picture {
	s.mu.Lock()
	s.calls = append(s.calls, append([]string(nil), ids...))
	s.at = append(s.at, s.clk.now())
	hold := s.hold
	s.mu.Unlock()
	if hold != nil {
		return hold
	}
	ch := make(chan Picture, len(ids))
	for _, id := range ids {
		ch <- Picture{WindowID: id, Img: image.NewRGBA(image.Rect(0, 0, 4, 3)), At: s.clk.now()}
	}
	close(ch)
	return ch
}

func (s *snapCapture) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *snapCapture) times() []time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Time(nil), s.at...)
}

func newTestSnapshots(t *testing.T) (*Snapshots, *snapClock, *snapCapture, chan string) {
	t.Helper()
	clk := newSnapClock()
	cp := &snapCapture{clk: clk}
	s := NewSnapshots(cp.capture, time.Second)
	s.Now = clk.now
	s.After = clk.after
	landed := make(chan string, 64)
	s.OnPicture = func(id string) { landed <- id }
	s.SetWindows([]string{"a", "b"})
	return s, clk, cp, landed
}

func waitLanded(t *testing.T, landed chan string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-landed:
		case <-time.After(5 * time.Second):
			t.Fatalf("picture %d of %d did not land", i+1, n)
		}
	}
}

// Ten focus changes in 300 ms take one capture; the next change waits for
// the second to be over.
func TestSnapshotsDebounceOneSecond(t *testing.T) {
	s, clk, cp, landed := newTestSnapshots(t)
	for i := 0; i < 10; i++ {
		s.Event(Event{Kind: EvFocus, Window: Window{ID: "a"}})
		clk.advance(30 * time.Millisecond)
	}
	clk.advance(s.Settle)
	if n := cp.count(); n != 1 {
		t.Fatalf("%d captures for 10 focus events in 300 ms, want 1", n)
	}
	waitLanded(t, landed, 2)
	if _, ok := s.Get("a"); !ok {
		t.Fatal("no snapshot of a")
	}
	// A workspace change 100 ms after that capture: its capture waits
	// until a second has passed since the last one.
	clk.advance(100 * time.Millisecond)
	s.Event(Event{Kind: EvWorkspace, Window: Window{Workspace: "2"}})
	clk.advance(3 * time.Second)
	at := cp.times()
	if len(at) != 2 {
		t.Fatalf("%d captures, want 2", len(at))
	}
	if gap := at[1].Sub(at[0]); gap < time.Second {
		t.Fatalf("two captures %v apart, want at least a second", gap)
	}
}

// A closed window's picture goes at once, and a capture that lands after
// the close does not bring it back.
func TestSnapshotsDroppedOnClose(t *testing.T) {
	s, clk, cp, landed := newTestSnapshots(t)
	s.CaptureNow()
	waitLanded(t, landed, 2)
	if _, ok := s.Get("a"); !ok {
		t.Fatal("no picture of a")
	}
	s.Event(Event{Kind: EvClose, Window: Window{ID: "a"}})
	if _, ok := s.Get("a"); ok {
		t.Fatal("a's picture outlived its window")
	}
	if _, ok := s.Get("b"); !ok {
		t.Fatal("b's picture went with a")
	}
	// A capture already running when b closes.
	cp.mu.Lock()
	cp.hold = make(chan Picture, 1)
	hold := cp.hold
	cp.mu.Unlock()
	clk.advance(2 * time.Second)
	s.CaptureNow()
	s.Event(Event{Kind: EvClose, Window: Window{ID: "b"}})
	hold <- Picture{WindowID: "b", Img: image.NewRGBA(image.Rect(0, 0, 4, 3)), At: clk.now()}
	close(hold)
	time.Sleep(50 * time.Millisecond)
	if _, ok := s.Get("b"); ok {
		t.Fatal("a picture of a closed window was stored")
	}
	// A new window list drops the pictures of windows not in it.
	s.SetWindows([]string{"c"})
	cp.mu.Lock()
	cp.hold = nil
	cp.mu.Unlock()
	clk.advance(2 * time.Second)
	s.CaptureNow()
	waitLanded(t, landed, 1)
	if _, ok := s.Get("c"); !ok {
		t.Fatal("no picture of c")
	}
	s.SetWindows(nil)
	if _, ok := s.Get("c"); ok {
		t.Fatal("c's picture outlived the list")
	}
}

// The switcher's own panel is never in a picture: no capture starts while
// it is on screen or just hidden, and a picture finished after it showed
// is dropped.
func TestSnapshotsNeverWithThePanel(t *testing.T) {
	s, clk, cp, _ := newTestSnapshots(t)
	cp.mu.Lock()
	cp.hold = make(chan Picture, 2)
	hold := cp.hold
	cp.mu.Unlock()
	s.CaptureNow() // the session begins
	clk.advance(120 * time.Millisecond)
	s.PanelShown()
	clk.advance(5 * time.Millisecond)
	hold <- Picture{WindowID: "a", Img: image.NewRGBA(image.Rect(0, 0, 4, 3)), At: clk.now()}
	close(hold)
	time.Sleep(50 * time.Millisecond)
	if _, ok := s.Get("a"); ok {
		t.Fatal("a picture finished after the panel showed was kept")
	}
	cp.mu.Lock()
	cp.hold = nil
	cp.mu.Unlock()
	// While the panel is up, focus changes take no picture.
	n := cp.count()
	s.Event(Event{Kind: EvFocus, Window: Window{ID: "b"}})
	clk.advance(3 * time.Second)
	if cp.count() != n {
		t.Fatal("a capture started under the panel")
	}
	s.CaptureNow()
	if cp.count() != n {
		t.Fatal("a session capture started under the panel")
	}
	// Hidden: the capture asked for meanwhile runs once the panel is
	// surely gone.
	s.PanelHidden()
	hiddenAt := clk.now()
	for cp.count() == n && clk.now().Sub(hiddenAt) < 3*time.Second {
		clk.advance(10 * time.Millisecond)
	}
	if cp.count() != n+1 {
		t.Fatal("the focus change under the panel never took its snapshot")
	}
	if d := clk.now().Sub(hiddenAt); d < s.Grace {
		t.Fatalf("captured %v after the hide, within the grace of %v", d, s.Grace)
	}
}

// A picture older than the stored one does not replace it, and a picture
// with no image is not kept.
func TestSnapshotsNewerWins(t *testing.T) {
	s, clk, cp, landed := newTestSnapshots(t)
	hold := make(chan Picture, 3)
	cp.mu.Lock()
	cp.hold = hold
	cp.mu.Unlock()
	newer := image.NewRGBA(image.Rect(0, 0, 2, 2))
	t0 := clk.now()
	s.CaptureNow()
	hold <- Picture{WindowID: "a", Img: newer, At: t0.Add(time.Second)}
	hold <- Picture{WindowID: "a", Img: image.NewRGBA(image.Rect(0, 0, 1, 1)), At: t0}
	hold <- Picture{WindowID: "b"}
	close(hold)
	waitLanded(t, landed, 1)
	time.Sleep(50 * time.Millisecond)
	if img, ok := s.Get("a"); !ok || img != image.Image(newer) {
		t.Fatal("an older picture replaced a newer one")
	}
	if _, ok := s.Get("b"); ok {
		t.Fatal("a picture with no image was kept")
	}
}

// OpenOnly (COSMIC): focus and workspace changes take no picture; a
// session's begin still does.
func TestSnapshotsOpenOnly(t *testing.T) {
	s, clk, cp, landed := newTestSnapshots(t)
	s.OpenOnly = true
	s.Event(Event{Kind: EvFocus, Window: Window{ID: "a"}})
	s.Event(Event{Kind: EvWorkspace, Window: Window{Workspace: "2"}})
	clk.advance(5 * time.Second)
	if n := cp.count(); n != 0 {
		t.Fatalf("%d captures after focus and workspace changes, want 0", n)
	}
	s.CaptureNow()
	waitLanded(t, landed, 2)
	if n := cp.count(); n != 1 {
		t.Fatalf("%d captures at a session's begin, want 1", n)
	}
	// A change while the panel shows does not queue one for later.
	s.PanelShown()
	s.Event(Event{Kind: EvFocus, Window: Window{ID: "b"}})
	s.PanelHidden()
	clk.advance(5 * time.Second)
	if n := cp.count(); n != 1 {
		t.Fatalf("%d captures, want still 1", n)
	}
}

// The COSMIC backend says it pictures any window live.
func TestCosmicCapturesLive(t *testing.T) {
	lc, ok := NewCosmic("/nonexistent").(LiveCapturer)
	if !ok || !lc.CapturesLive() {
		t.Fatal("the COSMIC backend is not a LiveCapturer")
	}
	if _, ok := NewI3IPC("/nonexistent").(LiveCapturer); ok {
		t.Fatal("the i3 backend claims live captures")
	}
}
