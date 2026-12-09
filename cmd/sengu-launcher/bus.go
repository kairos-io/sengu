package main

import (
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
)

// The session-bus name the resident launcher owns. `sengu launcher
// toggle` (Super+Esc through sengu-menu) calls Toggle on it.
const (
	busName  = "io.kairos.SenguLauncher1"
	busPath  = dbus.ObjectPath("/io/kairos/SenguLauncher1")
	busIface = "io.kairos.SenguLauncher1"
)

const introspectXML = `<node>
  <interface name="` + busIface + `">
    <method name="Show"/>
    <method name="Hide"/>
    <method name="Toggle"/>
  </interface>` + introspect.IntrospectDataString + `</node>`

// window is one open launcher window, as the daemon sees it.
type window interface {
	// close asks the window to close; it reports closed itself when it is
	// gone. It never blocks and may be called from any goroutine.
	close()
	// wedged tells the window the daemon gave it up: it did not
	// acknowledge its Show (d.shown) within windowWedgeTimeout. The
	// window must not be reused; if its goroutine ever wakes up, it
	// closes without showing. It never blocks.
	wedged()
}

// host opens windows: Gio's in the program, a fake in the tests.
type host interface {
	// open shows a new window. It must call d.closed(w) once the window is
	// gone, whoever closed it.
	open(d *daemon) window
}

// windowWedgeTimeout is how long a window has to acknowledge a Show
// (d.shown) before the daemon gives it up and opens a new one: the
// window's goroutine is stuck (in eglSwapBuffers, or waiting for a
// configure the compositor never sends) and would never show again.
// Mapping the kept window takes one round trip and one frame, well under
// it.
const windowWedgeTimeout = time.Second

type msgKind int

const (
	msgShow msgKind = iota
	msgHide
	msgToggle
	msgClosed
	// msgShown: the window acknowledged its Show.
	msgShown
	// msgWedgeCheck: windowWedgeTimeout passed since the Show of w.
	msgWedgeCheck
)

type msg struct {
	kind msgKind
	w    window
	// focusLost marks a msgClosed sent because the window lost the
	// keyboard focus.
	focusLost bool
}

// toggleGrace is how long after a focus-loss close a Toggle is taken as
// the close it already was. On COSMIC a click on the Sengu mark first
// moves the focus to the panel, which closes the window, and only then
// runs sengu-menu, whose Toggle would open it again.
const toggleGrace = 300 * time.Millisecond

// daemon is the resident launcher: it owns the bus name and opens and
// closes the window. Its state changes on one goroutine (run); the bus
// methods only post to it, so no handler touches a window.
type daemon struct {
	host host
	msgs chan msg

	// now is the clock; a test replaces it.
	now func() time.Time
	// focusClosed is when the last focus-loss close happened; set and
	// read only by run.
	focusClosed time.Time
	// unacked is the window whose Show is not acknowledged yet, and
	// retried says it already replaces a window given up for the same
	// Show; set and read only by run.
	unacked window
	retried bool

	mu  sync.Mutex
	win window // nil while hidden; set only by run
}

func newDaemon(h host) *daemon {
	return &daemon{host: h, msgs: make(chan msg, 16), now: time.Now}
}

func (d *daemon) post(m msg) { d.msgs <- m }

// closed reports that w is gone (Esc, a launch, focus loss, a Hide).
func (d *daemon) closed(w window) { d.post(msg{kind: msgClosed, w: w}) }

// lostFocus reports that w closed because it lost the keyboard focus.
func (d *daemon) lostFocus(w window) { d.post(msg{kind: msgClosed, w: w, focusLost: true}) }

// shown reports that w acknowledged its Show: its goroutine took it and,
// where the window is kept between Shows, drew it.
func (d *daemon) shown(w window) { d.post(msg{kind: msgShown, w: w}) }

// open asks the host for a window for a Show, and checks after
// windowWedgeTimeout that the window acknowledged it.
func (d *daemon) open(retry bool) window {
	w := d.host.open(d)
	d.unacked, d.retried = w, retry
	time.AfterFunc(windowWedgeTimeout, func() { d.post(msg{kind: msgWedgeCheck, w: w}) })
	return w
}

// visible says whether a window is open.
func (d *daemon) visible() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.win != nil
}

// run handles the messages until msgs is closed.
func (d *daemon) run() {
	for m := range d.msgs {
		d.mu.Lock()
		win := d.win
		d.mu.Unlock()
		switch m.kind {
		case msgToggle:
			if win != nil {
				win.close()
				win = nil
			} else if !d.focusClosed.IsZero() && d.now().Sub(d.focusClosed) < toggleGrace {
				// The click that sent this Toggle already closed the
				// window by taking its focus.
				d.focusClosed = time.Time{}
			} else {
				win = d.open(false)
			}
		case msgShow:
			d.focusClosed = time.Time{}
			if win == nil {
				win = d.open(false)
			}
		case msgHide:
			if win != nil {
				win.close()
				win = nil
			}
		case msgClosed:
			if win == m.w {
				win = nil
				if m.focusLost {
					d.focusClosed = d.now()
				}
			}
		case msgShown:
			if d.unacked == m.w {
				d.unacked = nil
			}
		case msgWedgeCheck:
			if d.unacked != m.w {
				break
			}
			d.unacked = nil
			if win != m.w {
				// Closed or hidden since: nothing waits for it.
				break
			}
			// The window's goroutine is stuck: give it up and show a new
			// window. Once per Show, so a desktop where no window ever
			// acknowledges does not get a new one every second.
			win.wedged()
			if d.retried {
				fmt.Fprintf(os.Stderr, "sengu-launcher: the new window did not show within %v either\n", windowWedgeTimeout)
				win = nil
				break
			}
			fmt.Fprintf(os.Stderr, "sengu-launcher: the window did not show within %v; opening a new one\n", windowWedgeTimeout)
			win = d.open(true)
		}
		d.mu.Lock()
		d.win = win
		d.mu.Unlock()
	}
}

// busObject is the exported object: each method posts and returns.
type busObject struct{ d *daemon }

func (b busObject) Show() *dbus.Error   { b.d.post(msg{kind: msgShow}); return nil }
func (b busObject) Hide() *dbus.Error   { b.d.post(msg{kind: msgHide}); return nil }
func (b busObject) Toggle() *dbus.Error { b.d.post(msg{kind: msgToggle}); return nil }

// export puts the object on conn.
func export(conn *dbus.Conn, d *daemon) error {
	if err := conn.Export(busObject{d}, busPath, busIface); err != nil {
		return err
	}
	return conn.Export(introspect.Introspectable(introspectXML), busPath, "org.freedesktop.DBus.Introspectable")
}

// claim asks for the bus name: owned is false when another launcher has
// it.
func claim(conn *dbus.Conn) (owned bool, err error) {
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return false, err
	}
	return reply == dbus.RequestNameReplyPrimaryOwner || reply == dbus.RequestNameReplyAlreadyOwner, nil
}

// toggleOwner calls Toggle on the launcher that owns the name.
func toggleOwner(conn *dbus.Conn) error {
	return conn.Object(busName, busPath).Call(busIface+".Toggle", dbus.FlagNoAutoStart).Err
}
