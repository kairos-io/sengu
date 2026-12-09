//go:build !nox11

package main

// The X11 calls of the keyboard grab (grab.go), on a connection of the
// daemon's own. Only keyGrab's goroutine uses it.

/*
#cgo pkg-config: x11
#include <stdlib.h>
#include <poll.h>
#include <X11/Xlib.h>
#include <X11/XKBlib.h>

static int sengu_grab(Display *d) {
	return XGrabKeyboard(d, DefaultRootWindow(d), False, GrabModeAsync, GrabModeAsync, CurrentTime);
}

static void sengu_ungrab(Display *d) {
	XUngrabKeyboard(d, CurrentTime);
	XFlush(d);
}

// sengu_alt_down: whether a key on Mod1 is down now.
static int sengu_alt_down(Display *d) {
	char keys[32];
	XModifierKeymap *m;
	int i, down = 0;

	XQueryKeymap(d, keys);
	m = XGetModifierMapping(d);
	if (m == NULL)
		return 1;
	for (i = 0; i < m->max_keypermod; i++) {
		KeyCode kc = m->modifiermap[Mod1MapIndex * m->max_keypermod + i];
		if (kc != 0 && (keys[kc / 8] & (1 << (kc % 8))))
			down = 1;
	}
	XFreeModifiermap(m);
	return down;
}

// sengu_next waits up to ms for a key event. It returns 1 with the event
// in the out values, 0 when none came, -1 when the connection is lost.
static int sengu_next(Display *d, int ms, unsigned int *code, unsigned long *sym, unsigned int *state, int *press) {
	XEvent ev;

	for (;;) {
		if (XPending(d) == 0) {
			struct pollfd p = { .fd = ConnectionNumber(d), .events = POLLIN };
			int r = poll(&p, 1, ms);
			if (r <= 0)
				return 0;
			if (p.revents & (POLLERR | POLLHUP | POLLNVAL))
				return -1;
			if (XPending(d) == 0)
				return 0;
		}
		XNextEvent(d, &ev);
		switch (ev.type) {
		case KeyPress:
		case KeyRelease:
			*code = ev.xkey.keycode;
			*sym = XLookupKeysym(&ev.xkey, 0);
			*state = ev.xkey.state;
			*press = ev.type == KeyPress;
			return 1;
		case MappingNotify:
			XRefreshKeyboardMapping(&ev.xmapping);
			break;
		}
	}
}

static Display *sengu_open(void) {
	Display *d;

	XInitThreads();
	d = XOpenDisplay(NULL);
	if (d == NULL)
		return NULL;
	// No release and press pair for a held key's repeat: a held Tab
	// steps, a held Alt does not look released.
	XkbSetDetectableAutoRepeat(d, True, NULL);
	return d;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"time"
)

// x11Conn is the grab's own X connection.
type x11Conn struct {
	dpy *C.Display
}

// openXConn connects to the X server of an X11 session (DISPLAY set, no
// WAYLAND_DISPLAY: the X11 build on i3). Elsewhere the window reads the
// keys, and it returns errNoGrab.
func openXConn(getenv func(string) string) (xconn, error) {
	if getenv("DISPLAY") == "" || getenv("WAYLAND_DISPLAY") != "" {
		return nil, errNoGrab
	}
	d := C.sengu_open()
	if d == nil {
		return nil, fmt.Errorf("cannot connect to the X server %q", getenv("DISPLAY"))
	}
	return &x11Conn{dpy: d}, nil
}

func (c *x11Conn) grab() (bool, error) {
	switch r := C.sengu_grab(c.dpy); r {
	case C.GrabSuccess:
		return false, nil
	case C.AlreadyGrabbed, C.GrabFrozen:
		return true, nil
	default:
		return false, fmt.Errorf("XGrabKeyboard: %d", int(r))
	}
}

func (c *x11Conn) ungrab() { C.sengu_ungrab(c.dpy) }

func (c *x11Conn) altDown() bool { return C.sengu_alt_down(c.dpy) != 0 }

func (c *x11Conn) next(d time.Duration) (xKey, bool, error) {
	var (
		code, state C.uint
		sym         C.ulong
		press       C.int
	)
	switch C.sengu_next(c.dpy, C.int(d/time.Millisecond), &code, &sym, &state, &press) {
	case 1:
		return xKey{code: uint8(code), sym: uint32(sym), state: uint16(state), press: press != 0}, true, nil
	case 0:
		return xKey{}, false, nil
	default:
		return xKey{}, false, errors.New("the X connection is lost")
	}
}

func (c *x11Conn) close() { C.XCloseDisplay(c.dpy) }
