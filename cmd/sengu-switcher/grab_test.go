package main

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// fakeX is the X server for the grab: the first busy tries find the
// keyboard taken (i3's binding), keys are what the test types.
type fakeX struct {
	mu      sync.Mutex
	busy    int  // tries left that find the keyboard taken; <0: always
	fail    bool // the grab cannot be taken at all
	alt     bool // Alt is down when the grab is taken
	held    bool
	grabs   int
	ungrabs int
	closed  bool
	keys    chan xKey
	lost    chan struct{}
}

func newFakeX() *fakeX {
	return &fakeX{alt: true, keys: make(chan xKey, 16), lost: make(chan struct{})}
}

func (x *fakeX) grab() (bool, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.held {
		panic("grab while held")
	}
	if x.fail {
		return false, errors.New("GrabNotViewable")
	}
	if x.busy != 0 {
		if x.busy > 0 {
			x.busy--
		}
		return true, nil
	}
	x.held = true
	x.grabs++
	return false, nil
}

func (x *fakeX) ungrab() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.held {
		panic("ungrab while not held")
	}
	x.held = false
	x.ungrabs++
}

func (x *fakeX) altDown() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.alt
}

func (x *fakeX) next(d time.Duration) (xKey, bool, error) {
	select {
	case k := <-x.keys:
		return k, true, nil
	case <-x.lost:
		return xKey{}, false, errors.New("lost")
	case <-time.After(d):
		return xKey{}, false, nil
	}
}

func (x *fakeX) close() {
	x.mu.Lock()
	x.closed = true
	x.mu.Unlock()
}

func (x *fakeX) state() (held bool, grabs, ungrabs int, closed bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.held, x.grabs, x.ungrabs, x.closed
}

func (x *fakeX) isHeld() bool   { h, _, _, _ := x.state(); return h }
func (x *fakeX) released() bool { h, g, u, _ := x.state(); return !h && g > 0 && g == u }

// newGrabRig is the stock (i3) daemon with the keyboard grab over x.
func newGrabRig(t *testing.T, x *fakeX, patience time.Duration) (*rig, context.CancelFunc) {
	t.Helper()
	r := &rig{be: newFakeBackend(threeWindows()...), h: &fakeHost{}, tm: &timers{}, clk: &fakeClock{t: time.Unix(1000, 0)}}
	r.d = newDaemon(r.be, r.h)
	r.d.now = r.clk.now
	r.d.after = r.tm.after
	r.d.grab = startKeyGrab(x, r.d.post, patience)
	r.grab = r.d.grab
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go r.d.run(ctx)
	return r, cancel
}

// press and release are the grab's key events with Alt (Mod1) held.
func press(sym uint32) xKey { return xKey{sym: sym, state: xMod1Mask, press: true} }
func altRelease() xKey      { return xKey{code: 64, sym: xkAltL, state: xMod1Mask} }

// tick fires the session's quick-tap timer: the stock build makes and
// maps its window.
func (r *rig) tick(t *testing.T) *fakeWindow {
	t.Helper()
	waitFor(t, "the tick timer", func() bool {
		r.tm.mu.Lock()
		defer r.tm.mu.Unlock()
		for _, x := range r.tm.ts {
			if x.d == switcher.QuickTap {
				return true
			}
		}
		return false
	})
	r.clk.add(switcher.QuickTap)
	r.tm.fire(switcher.QuickTap)
	return r.win(t, 0)
}

func TestXKeysOf(t *testing.T) {
	alt := uint16(xMod1Mask)
	k := func(c switcher.KeyCode) []switcher.Key { return []switcher.Key{{Code: c}} }
	commit := []switcher.Key{{Code: switcher.KeyAlt, Release: true}}
	for _, tc := range []struct {
		name string
		in   xKey
		want []switcher.Key
	}{
		{"Tab", xKey{code: 23, sym: xkTab, state: alt, press: true}, k(switcher.KeyTab)},
		{"Shift+Tab", xKey{code: 23, sym: xkTab, state: alt | xShiftMask, press: true}, k(switcher.KeyShiftTab)},
		{"ISO_Left_Tab", xKey{code: 23, sym: xkISOLeftTab, state: alt, press: true}, k(switcher.KeyShiftTab)},
		{"Tab release", xKey{code: 23, sym: xkTab, state: alt}, nil},
		{"above Tab us", xKey{code: 49, sym: 0x60, state: alt, press: true}, k(switcher.KeyAboveTab)},
		{"above Tab it", xKey{code: 49, sym: 0x5c, state: alt, press: true}, k(switcher.KeyAboveTab)},
		{"above Tab es", xKey{code: 49, sym: 0xba, state: alt, press: true}, k(switcher.KeyAboveTab)},
		{"above Tab dead", xKey{code: 49, sym: 0xfe50, state: alt, press: true}, k(switcher.KeyAboveTab)},
		{"backslash elsewhere", xKey{code: 51, sym: 0x5c, state: alt, press: true}, nil},
		{"Left", xKey{code: 113, sym: xkLeft, state: alt, press: true}, k(switcher.KeyLeft)},
		{"Right", xKey{code: 114, sym: xkRight, state: alt, press: true}, k(switcher.KeyRight)},
		{"Up", xKey{code: 111, sym: xkUp, state: alt, press: true}, k(switcher.KeyUp)},
		{"Down", xKey{code: 116, sym: xkDown, state: alt, press: true}, k(switcher.KeyDown)},
		{"W", xKey{code: 25, sym: xkw, state: alt, press: true}, k(switcher.KeyW)},
		{"W on azerty", xKey{code: 52, sym: xkw, state: alt, press: true}, k(switcher.KeyW)},
		{"Q", xKey{code: 24, sym: xkq, state: alt, press: true}, k(switcher.KeyQ)},
		{"Esc", xKey{code: 9, sym: xkEscape, state: alt, press: true}, k(switcher.KeyEsc)},
		{"other key", xKey{code: 38, sym: 0x61, state: alt, press: true}, nil},
		{"Alt_L release", xKey{code: 64, sym: xkAltL, state: alt}, commit},
		{"Alt_R release", xKey{code: 108, sym: xkAltR, state: alt}, commit},
		{"Meta_L release", xKey{code: 64, sym: xkMetaL, state: alt}, commit},
		{"Alt press", xKey{code: 64, sym: xkAltL, press: true}, nil},
		{"Shift press", xKey{code: 50, sym: 0xffe1, state: alt, press: true}, nil},
		// Alt is up: the release was missed, so commit; Esc still cancels.
		{"Tab with Alt up", xKey{code: 23, sym: xkTab, press: true}, commit},
		{"Esc with Alt up", xKey{code: 9, sym: xkEscape, press: true}, k(switcher.KeyEsc)},
	} {
		if got := xKeysOf(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Alt let go before the grab was taken: the previous app is focused, no
// window is made and the keyboard is given back.
func TestGrabQuickTapCommitsWithoutPanel(t *testing.T) {
	x := newFakeX()
	x.alt = false
	r, _ := newGrabRig(t, x, grabPatience)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "focus", func() bool { return len(r.be.focusedIDs()) == 1 })
	if got := r.be.focusedIDs(); !reflect.DeepEqual(got, []string{"t1"}) {
		t.Fatalf("focused %v, want t1", got)
	}
	waitFor(t, "the keyboard given back", x.released)
	r.tm.fire(switcher.QuickTap)
	time.Sleep(20 * time.Millisecond)
	if n := len(r.h.windows()); n != 0 {
		t.Fatalf("%d windows made for a quick tap", n)
	}
}

// i3 holds the keyboard while the Tab of its binding is down: the grab is
// tried again until it is free. Then the keys come from the grab.
func TestGrabWaitsForI3BindingThenReadsKeys(t *testing.T) {
	x := newFakeX()
	x.busy = 5
	r, _ := newGrabRig(t, x, grabPatience)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "the grab", x.isHeld)
	// A Tab within 50 ms of the bus call counts as its twin (the
	// session's dedupe); this one is later.
	r.clk.add(60 * time.Millisecond)
	x.keys <- press(xkTab)
	w := r.tick(t)
	c := cmdWhere(t, w, "the panel on the third app", func(c winCmd) bool {
		return c.show && c.visible && c.view.sel == switcher.Selection{App: 2}
	})
	if c.view.apps[2].ID != "org.gnome.Nautilus" {
		t.Fatalf("apps %v", appIDs(c.view.apps))
	}
	x.keys <- altRelease()
	waitFor(t, "focus", func() bool { return len(r.be.focusedIDs()) == 1 })
	if got := r.be.focusedIDs(); !reflect.DeepEqual(got, []string{"n1"}) {
		t.Fatalf("focused %v, want n1", got)
	}
	waitFor(t, "the keyboard given back", x.released)
	waitFor(t, "the window closed", w.isDropped)
}

// Every end of a session gives the keyboard back.
func TestGrabUngrabsOnEveryPath(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(t *testing.T, r *rig, x *fakeX, cancel context.CancelFunc)
	}{
		{"commit", func(t *testing.T, r *rig, x *fakeX, _ context.CancelFunc) { x.keys <- altRelease() }},
		{"Esc", func(t *testing.T, r *rig, x *fakeX, _ context.CancelFunc) { x.keys <- press(xkEscape) }},
		{"bus Hide", func(t *testing.T, r *rig, x *fakeX, _ context.CancelFunc) { r.d.post(msg{kind: msgHide}) }},
		{"click", func(t *testing.T, r *rig, x *fakeX, _ context.CancelFunc) {
			r.tick(t)
			r.d.post(msg{kind: msgClick, ref: switcher.Ref{AppID: "org.gnome.Nautilus"}})
		}},
		{"window gone", func(t *testing.T, r *rig, x *fakeX, _ context.CancelFunc) {
			w := r.tick(t)
			cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.visible })
			r.d.post(msg{kind: msgGone, w: w})
		}},
		{"W then Q", func(t *testing.T, r *rig, x *fakeX, _ context.CancelFunc) {
			// Closing windows keeps the session; Esc then ends it.
			x.keys <- press(xkDown)
			x.keys <- press(xkw)
			x.keys <- press(xkq)
			waitFor(t, "closes", func() bool {
				r.be.mu.Lock()
				defer r.be.mu.Unlock()
				return len(r.be.closed) >= 2
			})
			if !x.isHeld() {
				t.Fatal("W or Q gave the keyboard back")
			}
			x.keys <- press(xkEscape)
		}},
		{"daemon exit", func(t *testing.T, r *rig, x *fakeX, cancel context.CancelFunc) {
			cancel()
			waitFor(t, "the connection closed", func() bool { _, _, _, c := x.state(); return c })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newFakeX()
			r, cancel := newGrabRig(t, x, grabPatience)
			r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
			waitFor(t, "the grab", x.isHeld)
			tc.end(t, r, x, cancel)
			waitFor(t, "the keyboard given back", x.released)
		})
	}
}

// Another program holds the keyboard for good: the window reads the keys,
// and the next session tries the grab again.
func TestGrabBusyFallsBackToWindow(t *testing.T) {
	x := newFakeX()
	x.busy = -1
	r, _ := newGrabRig(t, x, 30*time.Millisecond)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.tick(t)
	cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.visible })
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyAlt, Release: true}})
	waitFor(t, "focus", func() bool { return len(r.be.focusedIDs()) == 1 })
	if _, g, _, _ := x.state(); g != 0 {
		t.Fatalf("%d grabs", g)
	}
	// The keyboard is free again for the next Alt+Tab.
	x.mu.Lock()
	x.busy = 0
	x.mu.Unlock()
	waitFor(t, "the first window closed", w.isDropped)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "the grab of the second session", x.isHeld)
}

// The grab's connection is lost under an open session: the session goes
// on with the window's keys.
func TestGrabLostFallsBackToWindow(t *testing.T) {
	x := newFakeX()
	r, _ := newGrabRig(t, x, grabPatience)
	g := r.grab
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "the grab", x.isHeld)
	close(x.lost)
	select {
	case <-g.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the grab's goroutine did not end")
	}
	w := r.tick(t)
	cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.visible })
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyAlt, Release: true}})
	waitFor(t, "focus", func() bool { return len(r.be.focusedIDs()) == 1 })
}

// Alt+Tab held with Tab down past the quick tap: i3 maps and focuses the
// panel, then frees the keyboard when Tab goes up, and taking the grab
// sends the panel a FocusOut (NotifyGrab). The session goes on, and the
// keys come from the grab.
func TestGrabFocusOutKeepsSession(t *testing.T) {
	x := newFakeX()
	x.busy = -1 // i3's binding holds the keyboard while Tab is down
	r, _ := newGrabRig(t, x, grabPatience)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.tick(t)
	cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.show && c.visible })
	r.d.post(msg{kind: msgFocusIn, w: w})
	x.mu.Lock()
	x.busy = 0 // Tab released
	x.mu.Unlock()
	waitFor(t, "the grab", x.isHeld)
	r.d.post(msg{kind: msgFocusOut, w: w})
	r.clk.add(60 * time.Millisecond)
	x.keys <- press(xkTab)
	cmdWhere(t, w, "the panel on the third app", func(c winCmd) bool {
		return c.show && c.visible && c.view.sel == switcher.Selection{App: 2}
	})
	if w.isDropped() || !x.isHeld() {
		t.Fatal("the grab's focus-out ended the session")
	}
	x.keys <- altRelease()
	waitFor(t, "focus", func() bool { return len(r.be.focusedIDs()) == 1 })
	if got := r.be.focusedIDs(); !reflect.DeepEqual(got, []string{"n1"}) {
		t.Fatalf("focused %v, want n1", got)
	}
	waitFor(t, "the keyboard given back", x.released)
}

// Without the grab (another program holds the keyboard), a focus-out
// still cancels the session.
func TestFocusOutWithoutGrabCancels(t *testing.T) {
	x := newFakeX()
	x.busy = -1
	r, _ := newGrabRig(t, x, 30*time.Millisecond)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.tick(t)
	cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.visible })
	time.Sleep(60 * time.Millisecond) // the grab gives up
	r.d.post(msg{kind: msgFocusOut, w: w})
	waitFor(t, "the window closed", w.isDropped)
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v", got)
	}
}

// i3: the daemon's keyboard grab reads the keys wherever the focus is, so
// a window that never gets the focus (behind a fullscreen window) does not
// end the session while the grab is held or still being taken.
func TestFocusWatchdogLeavesTheGrabAlone(t *testing.T) {
	x := newFakeX()
	r, _ := newGrabRig(t, x, grabPatience)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.tick(t)
	cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.show && c.visible })
	waitFor(t, "the grab", x.isHeld)
	r.clk.add(focusWatchdog)
	time.Sleep(30 * time.Millisecond)
	if n := r.tm.fire(focusWatchdog); n != 0 {
		t.Errorf("%d focus watchdogs armed while the grab reads the keys", n)
	}
	time.Sleep(30 * time.Millisecond)
	if got := r.be.focusedIDs(); len(got) != 0 || w.isDropped() {
		t.Fatalf("the watchdog ended a grabbed session: focused %v, dropped %v", got, w.isDropped())
	}
	x.keys <- altRelease()
	waitFor(t, "focus", func() bool { return len(r.be.focusedIDs()) == 1 })
	waitFor(t, "the keyboard given back", x.released)
}

// i3 without the grab (another program holds the keyboard): the window
// reads the keys, so the watchdog, armed when the grab failed, commits a
// session whose window never got the focus.
func TestFocusWatchdogWithoutTheGrabCommits(t *testing.T) {
	x := newFakeX()
	x.busy = -1
	r, _ := newGrabRig(t, x, 30*time.Millisecond)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.tick(t)
	cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.visible })
	fireFocusWatch(t, r)
	waitFor(t, "the commit", func() bool { return len(r.be.focusedIDs()) == 1 })
	if got := r.be.focusedIDs(); !reflect.DeepEqual(got, []string{"t1"}) {
		t.Fatalf("focused %v, want t1", got)
	}
	waitFor(t, "the window closed", w.isDropped)
}
