package main

import (
	"errors"
	"time"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// The keyboard grab on i3 (X11, stock Gio). The X11 window is opaque and
// made only when the panel's first frame is due, so it cannot be there to
// take a quick Alt release, and while i3 maps and focuses it the keys go
// elsewhere. So for each session the daemon takes the keyboard itself, on
// a connection of its own (XGrabKeyboard on the root window): while it
// holds it, every key event comes to that connection, not to the window
// and not to i3's bindings. It reads Alt's state when the grab is taken
// (XQueryKeymap), then the Alt release, Tab and Shift+Tab, the key above
// Tab (keycode 49), the arrows, W, Q and Esc, and hands them to the
// session on the daemon's loop. Every end of a session gives the keyboard
// back. When the grab cannot be taken, the window reads the keys as on
// the other desktops.
//
// The X calls are behind xconn (x11grab.go in the X11 build, a fake in the
// tests); keyGrab's goroutine is the only one that makes them.

// errNoGrab: this session's window reads the keys (Wayland, or a build
// without X11); not an error to report.
var errNoGrab = errors.New("no keyboard grab here")

// grabPatience is how long a session tries to take the keyboard. i3
// itself holds it while the Tab of its Alt+Tab binding is down (the
// binding is a passive grab, active until the key is released), so the
// first tries fail with AlreadyGrabbed.
const grabPatience = time.Second

// grabRetry is the wait between two tries.
const grabRetry = 5 * time.Millisecond

// grabPoll bounds each wait for a key event, so a command (a new session,
// an end) waits at most that long.
const grabPoll = 10 * time.Millisecond

// xKey is one key event read from the grab.
type xKey struct {
	// code is the X keycode (the evdev code plus 8).
	code uint8
	// sym is the key's first-level keysym (XLookupKeysym index 0), so
	// Shift does not change it.
	sym uint32
	// state is the modifier mask before the event.
	state uint16
	press bool
}

// xconn is the X server as the grab needs it.
type xconn interface {
	// grab is XGrabKeyboard on the root window. busy: another client
	// holds the keyboard (AlreadyGrabbed or GrabFrozen), try again; err:
	// it cannot be taken at all.
	grab() (busy bool, err error)
	// ungrab is XUngrabKeyboard, flushed.
	ungrab()
	// altDown reads the keyboard (XQueryKeymap): whether a key on Mod1,
	// Alt, is down.
	altDown() bool
	// next waits up to d for a key event; ok is false when none came.
	// An error means the connection is lost.
	next(d time.Duration) (k xKey, ok bool, err error)
	// close closes the connection.
	close()
}

// X11 values the mapping reads (X11/X.h, X11/keysymdef.h).
const (
	xShiftMask = 1 << 0
	xMod1Mask  = 1 << 3

	xKeycodeAboveTab = 49 // evdev KEY_GRAVE (41) + 8

	xkTab        = 0xff09
	xkISOLeftTab = 0xfe20
	xkEscape     = 0xff1b
	xkLeft       = 0xff51
	xkUp         = 0xff52
	xkRight      = 0xff53
	xkDown       = 0xff54
	xkMetaL      = 0xffe7
	xkMetaR      = 0xffe8
	xkAltL       = 0xffe9
	xkAltR       = 0xffea
	xkq          = 0x71
	xkw          = 0x77
)

func isAltSym(sym uint32) bool {
	return sym == xkAltL || sym == xkAltR || sym == xkMetaL || sym == xkMetaR
}

// xKeysOf maps a grabbed key event to the session's keys: none for a key
// the panel does not take. The key above Tab is matched by its keycode,
// the others by their keysym, as in the window.
//
// A press made with Alt up (no Mod1 in its state) means the Alt release
// was missed: it commits, unless it is Esc, which still cancels. The grab
// takes the whole keyboard, so a session must never wait on a release
// that already happened.
func xKeysOf(k xKey) []switcher.Key {
	if !k.press {
		if isAltSym(k.sym) {
			return []switcher.Key{{Code: switcher.KeyAlt, Release: true}}
		}
		return nil
	}
	if isAltSym(k.sym) {
		return nil
	}
	if k.state&xMod1Mask == 0 {
		if k.sym == xkEscape {
			return []switcher.Key{{Code: switcher.KeyEsc}}
		}
		return []switcher.Key{{Code: switcher.KeyAlt, Release: true}}
	}
	if k.code == xKeycodeAboveTab {
		return []switcher.Key{{Code: switcher.KeyAboveTab}}
	}
	var c switcher.KeyCode
	switch k.sym {
	case xkTab:
		c = switcher.KeyTab
		if k.state&xShiftMask != 0 {
			c = switcher.KeyShiftTab
		}
	case xkISOLeftTab:
		c = switcher.KeyShiftTab
	case xkLeft:
		c = switcher.KeyLeft
	case xkRight:
		c = switcher.KeyRight
	case xkUp:
		c = switcher.KeyUp
	case xkDown:
		c = switcher.KeyDown
	case xkw:
		c = switcher.KeyW
	case xkq:
		c = switcher.KeyQ
	case xkEscape:
		c = switcher.KeyEsc
	default:
		return nil
	}
	return []switcher.Key{{Code: c}}
}

// grabCmd asks the grab goroutine to take the keyboard for session gen
// (start) or to give it back.
type grabCmd struct {
	start bool
	gen   uint64
}

// keyGrab owns the grab's X connection and its goroutine. The daemon's
// loop calls start and stop; the goroutine posts msgGrab, msgGrabKey and
// msgGrabLost.
type keyGrab struct {
	cmds     chan grabCmd
	done     chan struct{}
	patience time.Duration
}

func newKeyGrab(x xconn, post func(msg)) *keyGrab {
	return startKeyGrab(x, post, grabPatience)
}

func startKeyGrab(x xconn, post func(msg), patience time.Duration) *keyGrab {
	g := &keyGrab{cmds: make(chan grabCmd, 16), done: make(chan struct{}), patience: patience}
	go g.loop(x, post)
	return g
}

// start takes the keyboard for session gen, giving back any grab of an
// older session first.
func (g *keyGrab) start(gen uint64) {
	select {
	case g.cmds <- grabCmd{start: true, gen: gen}:
	case <-g.done:
	}
}

// stop gives the keyboard back.
func (g *keyGrab) stop() {
	select {
	case g.cmds <- grabCmd{}:
	case <-g.done:
	}
}

// close gives the keyboard back and closes the connection; it waits a
// little for the goroutine to do it. (A process that dies loses its grab
// with its connection anyway.)
func (g *keyGrab) close() {
	select {
	case <-g.done:
		return
	default:
	}
	close(g.cmds)
	select {
	case <-g.done:
	case <-time.After(time.Second):
	}
}

type grabState int

const (
	grabIdle grabState = iota
	grabTrying
	grabHeld
)

// loop is the only goroutine that calls x.
func (g *keyGrab) loop(x xconn, post func(msg)) {
	defer close(g.done)
	defer x.close()
	state := grabIdle
	var gen uint64
	var deadline time.Time
	defer func() {
		if state == grabHeld {
			x.ungrab()
		}
	}()
	// apply takes a command; false when the daemon closed the grab.
	apply := func(c grabCmd, ok bool) bool {
		if state == grabHeld {
			x.ungrab()
		}
		state = grabIdle
		if !ok {
			return false
		}
		if c.start {
			state, gen, deadline = grabTrying, c.gen, time.Now().Add(g.patience)
		}
		return true
	}
	for {
		switch state {
		case grabIdle:
			c, ok := <-g.cmds
			if !apply(c, ok) {
				return
			}
		case grabTrying:
			busy, err := x.grab()
			switch {
			case err == nil && !busy:
				state = grabHeld
				post(msg{kind: msgGrab, sess: gen, grabbed: true, altDown: x.altDown()})
				continue
			case err != nil || time.Now().After(deadline):
				state = grabIdle
				post(msg{kind: msgGrab, sess: gen})
				continue
			}
			select {
			case c, ok := <-g.cmds:
				if !apply(c, ok) {
					return
				}
			case <-time.After(grabRetry):
			}
		case grabHeld:
			select {
			case c, ok := <-g.cmds:
				if !apply(c, ok) {
					return
				}
				continue
			default:
			}
			k, ok, err := x.next(grabPoll)
			if err != nil {
				// The server drops a grab with its connection.
				state = grabIdle
				post(msg{kind: msgGrabLost})
				return
			}
			if ok {
				post(msg{kind: msgGrabKey, sess: gen, xkey: k})
			}
		}
	}
}
