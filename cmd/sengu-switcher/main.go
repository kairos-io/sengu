// Command sengu-switcher is the window switcher on Alt+Tab: a panel with
// the apps as big icons and, under them, the selected app's windows as
// pictures. The session starts it resident (`sengu-switcher --daemon`);
// the desktop's Alt+Tab bindings run `sengu switcher next|previous|
// app-windows|hide`, which call it over the session bus. See
// docs/superpowers/specs/2026-12-09-sengu-switcher-design.md.
package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"sync"
	"sync/atomic"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/godbus/dbus/v5"

	"github.com/kairos-io/sengu/pkg/cosmictheme"
	"github.com/kairos-io/sengu/pkg/guikit"
	"github.com/kairos-io/sengu/pkg/i18n"
	"github.com/kairos-io/sengu/pkg/switcher"
)

// appID is the window's Wayland app_id and X11 class: the window rules of
// sway, i3 and niri float it and drop its border by this name, and the
// switcher never lists it.
const appID = "sengu-switcher"

func init() { app.ID = appID }

const usage = "usage: sengu-switcher [--daemon]"

// parseArgs reads the command line: --daemon or nothing. Both run the
// resident switcher; it shows only when a binding calls it.
func parseArgs(args []string) bool {
	return len(args) == 0 || (len(args) == 1 && args[0] == "--daemon")
}

func main() {
	i18n.Init()
	if !parseArgs(os.Args[1:]) {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	session, err := dbus.ConnectSessionBus()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sengu-switcher: no session bus: %v\n", err)
		os.Exit(1)
	}
	be, err := switcher.Detect(os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sengu-switcher: %v\n", err)
		os.Exit(1)
	}
	if grab := x11ScreenGrab(os.Getenv); grab != nil {
		// i3: window pictures from the root window's pixels.
		be = switcher.WithScreenGrab(be, grab)
	}
	d := newDaemon(be, nil)
	d.earlyMap, d.keep = persistentWindow, persistentWindow
	// The object first, then the name: `sengu switcher` calls as soon
	// as it sees the name owned.
	if err := export(session, d); err != nil {
		fmt.Fprintf(os.Stderr, "sengu-switcher: %v\n", err)
		os.Exit(1)
	}
	owned, err := claim(session)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sengu-switcher: %v\n", err)
		os.Exit(1)
	}
	if !owned {
		// Another switcher runs: nothing to do.
		os.Exit(0)
	}
	d.host = newGioHost(session)
	if !persistentWindow {
		// i3: the daemon takes the keyboard for each session (grab.go).
		switch x, err := openXConn(os.Getenv); {
		case err == nil:
			d.grab = newKeyGrab(x, d.post)
		case !errors.Is(err, errNoGrab):
			fmt.Fprintf(os.Stderr, "sengu-switcher: %v: the panel reads the keys\n", err)
		}
	}
	go d.run(context.Background())
	app.Main()
}

// gioHost makes the Gio windows and keeps what they share.
type gioHost struct {
	th     *guikit.Theme
	looks  *desktopLooks
	cosmic bool
	home   string
	scheme scheme
	// drawMu serialises drawing: the shaper and icon cache are shared
	// with a window that is being replaced.
	drawMu  sync.Mutex
	current atomic.Pointer[gioWindow]
}

func newGioHost(session *dbus.Conn) *gioHost {
	home, _ := os.UserHomeDir()
	h := &gioHost{th: guikit.NewTheme(), home: home, cosmic: sessionDesktop(os.ReadFile, os.Getenv) == "cosmic"}
	h.looks = newDesktopLooks(os.Getenv, h.invalidate)
	h.scheme.follow(session, h.invalidate)
	return h
}

// invalidate redraws the current window, if any.
func (h *gioHost) invalidate() {
	if w := h.current.Load(); w != nil {
		w.w.Invalidate()
	}
}

// palette is the running theme's: COSMIC's on COSMIC, else Sengu's day or
// night palette from the portal's last known colour scheme.
func (h *gioHost) palette() guikit.Palette {
	if h.cosmic {
		return guikit.CosmicPalette(cosmictheme.Load(cosmictheme.Dirs(os.Getenv, h.home), os.ReadFile))
	}
	return guikit.SenguPalette(h.scheme.dark())
}

// newWindow makes a window and starts its event loop.
func (h *gioHost) newWindow(d *daemon) window {
	gw := &gioWindow{w: new(app.Window)}
	h.current.Store(gw)
	go gw.run(h, d)
	return gw
}

// gioWindow is the switcher's window and its event loop. In the Wayland
// build it lives for the session: hiding unmaps it and the next Alt+Tab
// maps it again. In the stock build each session makes one.
type gioWindow struct {
	w *app.Window
	// mu guards next: the latest command, not yet taken. Each command
	// is a whole view, so a newer one replaces an older one: no queue
	// can reorder a hide and a show or keep old views (and their
	// pictures) alive.
	mu   sync.Mutex
	next *winCmd
	dead atomic.Bool
}

// post hands c to the loop, replacing a command it has not taken yet,
// and wakes it. It never blocks the daemon.
func (gw *gioWindow) post(c winCmd) {
	gw.mu.Lock()
	gw.next = &c
	gw.mu.Unlock()
	gw.w.Invalidate()
}

// taken is the latest command, if any, and clears it.
func (gw *gioWindow) taken() (winCmd, bool) {
	gw.mu.Lock()
	defer gw.mu.Unlock()
	if gw.next == nil {
		return winCmd{}, false
	}
	c := *gw.next
	gw.next = nil
	return c, true
}

// drop closes the window. Perform waits on the driver, which may be the
// wedged part, so it runs on a goroutine of its own.
func (gw *gioWindow) drop() {
	if gw.dead.Swap(true) {
		return
	}
	go gw.w.Perform(system.ActionClose)
}

// run is the window's event loop. Only this goroutine touches the window
// and its UI; it reads the session only through the views the daemon
// posts.
func (gw *gioWindow) run(h *gioHost, d *daemon) {
	w := gw.w
	// The transparent surface is chosen when the EGL context is made, so
	// its options come in the first Option call.
	w.Option(append(surfaceOptions(),
		app.Title("Sengu switcher"),
		app.Size(unit.Dp(windowW), unit.Dp(windowH)),
		app.MinSize(unit.Dp(windowW), unit.Dp(windowH)),
		app.MaxSize(unit.Dp(windowW), unit.Dp(windowH)),
		app.Decorated(false))...)
	u := NewUI(h.th, h.palette(), h.looks)
	u.onKey = func(k switcher.Key) { d.post(msg{kind: msgKey, key: k}) }
	u.onHover = func(s switcher.Selection) { d.post(msg{kind: msgHover, sel: s}) }
	u.onClick = func(s switcher.Selection) { d.post(msg{kind: msgClick, sel: s}) }
	var (
		ops op.Ops
		cur winCmd
		// have: a session's command is current; mapped: the window is
		// on screen; focused: it had the keyboard in this session.
		have, mapped, focused, started, warmed bool
		fitted                                 image.Point
		recentre                               recentring
	)
	take := func(c winCmd) {
		d.post(msg{kind: msgAck, w: gw, seq: c.seq})
		if !c.show {
			have, focused = false, false
			forgetView(&cur, u, &ops)
			if mapped && canHide(w) {
				setVisible(w, false)
				mapped = false
			}
			return
		}
		if !have {
			// A new session: the palette of now.
			u.pal = h.palette()
		}
		cur, have = c, true
		if !mapped {
			mapped, focused = true, false
			setVisible(w, true)
		}
		w.Invalidate()
	}
	for {
		e := w.Event()
		if c, ok := gw.taken(); ok {
			take(c)
		}
		if !started {
			started = true
			if !have {
				// Made ahead (prewarm): unmap before the first frame,
				// so it never appears.
				setVisible(w, false)
			}
		}
		switch e := e.(type) {
		case app.DestroyEvent:
			gw.dead.Store(true)
			h.current.CompareAndSwap(gw, nil)
			if e.Err != nil {
				fmt.Fprintf(os.Stderr, "sengu-switcher: %v\n", e.Err)
			}
			d.post(msg{kind: msgGone, w: gw})
			return
		case *app.ClosingEvent:
			// The compositor asked to close it: a window that can
			// unmap stays for the next Alt+Tab. Either way the session
			// is cancelled.
			if canHide(w) && !gw.dead.Load() {
				e.Abort()
			}
			if have {
				d.post(msg{kind: msgFocusOut, w: gw})
			}
		case app.ConfigEvent:
			if !have {
				continue
			}
			// Gio gives no modifier state with the keyboard, so the
			// focus-in cannot tell whether Alt is still held. The
			// patched Wayland build (0004) sends an Alt release key
			// event after the focus-in when Alt was already up; on i3
			// the daemon's keyboard grab reads Alt itself.
			if e.Config.Focused && !focused {
				focused = true
				d.post(msg{kind: msgFocusIn, w: gw})
			} else if !e.Config.Focused && focused {
				focused = false
				d.post(msg{kind: msgFocusOut, w: gw})
			}
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			h.drawMu.Lock()
			switch {
			case have && cur.visible:
				u.Layout(gtx, cur.view.apps, cur.view.sel, cur.view.pics)
			case have:
				// The empty frame: nothing drawn, but the keys are read,
				// and the panel is measured so the window geometry is
				// the panel's from the first commit (where the
				// compositor centres it).
				rec := op.Record(gtx.Ops)
				u.Layout(gtx, cur.view.apps, cur.view.sel, cur.view.pics)
				rec.Stop()
			case !warmed:
				// The hidden window's one frame: its shaders, glyphs
				// and fonts are ready for the first Alt+Tab.
				warmed = true
				u.Layout(gtx, nil, switcher.Selection{}, nil)
			}
			h.drawMu.Unlock()
			// The window now has the size asked for earlier: the window
			// manager has applied it, so centre it (i3 does not).
			if recentre.applied(e.Size) {
				centreWindow()
			}
			if have {
				setInputRegion(w, u.Panel())
				recentre.asked(fitWindow(w, gtx.Metric, u.Panel().Size(), &fitted))
			}
			e.Frame(gtx.Ops)
		}
	}
}

// forgetView is a hide's cleanup in the kept window: it keeps nothing of
// the session, above all no window's picture (the view, the UI's image
// cache and the last frame's ops all hold them).
func forgetView(cur *winCmd, u *UI, ops *op.Ops) {
	*cur = winCmd{}
	u.Forget()
	ops.Reset()
}

// recentring tracks a window that was resized after it mapped, on a window
// manager that centres a floating window only when it maps and keeps its
// top-left corner on a resize (i3). The window is centred when a frame
// arrives at the size asked for: the resize is then in effect, and the
// centring, which goes to the window manager by its own socket, cannot be
// handled before it.
type recentring struct{ want image.Point }

// asked notes that the window was asked to take size (zero: no resize).
func (r *recentring) asked(size image.Point) {
	if size != (image.Point{}) {
		r.want = size
	}
}

// applied reports whether a frame of the given size shows the resize that
// was asked for, once.
func (r *recentring) applied(frame image.Point) bool {
	if r.want == (image.Point{}) || frame != r.want {
		return false
	}
	r.want = image.Point{}
	return true
}
