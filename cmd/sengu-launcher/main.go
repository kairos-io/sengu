// Command sengu-launcher is the Sengu menu on Super+Esc: a Spotlight-style
// panel with the quick settings, one-tap actions and recent items, and a
// search over apps, Sengu System's pages, actions and switches. The session
// starts it resident (`sengu-launcher --daemon`); `sengu launcher toggle`
// shows and hides it over the session bus. See
// docs/superpowers/specs/2026-12-04-sengu-launcher-design.md.
package main

import (
	"context"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"github.com/kairos-io/sengu/pkg/appearance"
	"github.com/kairos-io/sengu/pkg/cosmicconfig"
	"github.com/kairos-io/sengu/pkg/cosmictheme"
	"github.com/kairos-io/sengu/pkg/flatpak"
	"github.com/kairos-io/sengu/pkg/guikit"
	"github.com/kairos-io/sengu/pkg/i18n"
	"github.com/kairos-io/sengu/pkg/launcher"
)

// appID is the window's Wayland app_id and X11 class: the window rules of
// sway, i3 and niri float, centre and keep it above by this name.
const appID = "sengu-launcher"

func init() { app.ID = appID }

const usage = "usage: sengu-launcher [--daemon]"

// parseArgs reads the command line: --daemon or nothing.
func parseArgs(args []string) (daemonMode, ok bool) {
	switch {
	case len(args) == 0:
		return false, true
	case len(args) == 1 && args[0] == "--daemon":
		return true, true
	}
	return false, false
}

func main() {
	i18n.Init()
	daemonMode, ok := parseArgs(os.Args[1:])
	if !ok {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	session, err := dbus.ConnectSessionBus()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sengu-launcher: no session bus: %v\n", err)
		os.Exit(1)
	}
	d := newDaemon(nil)
	if err := export(session, d); err != nil {
		fmt.Fprintf(os.Stderr, "sengu-launcher: %v\n", err)
		os.Exit(1)
	}
	owned, err := claim(session)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sengu-launcher: %v\n", err)
		os.Exit(1)
	}
	if !owned {
		// Another launcher runs: --daemon has nothing to do, a plain
		// start toggles that one.
		if daemonMode {
			os.Exit(0)
		}
		if err := toggleOwner(session); err != nil {
			fmt.Fprintf(os.Stderr, "sengu-launcher: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	d.host = newGioHost(session)
	go d.run()
	if !daemonMode {
		d.post(msg{kind: msgShow})
	} else if persistentWindow {
		// Made now and kept unmapped, so even the session's first
		// Super+Esc only maps a window that is ready.
		d.host.(*gioHost).prewarm(d)
	}
	app.Main()
}

// gioHost opens Gio windows over one index, kept for the life of the
// process.
type gioHost struct {
	session *dbus.Conn
	th      *guikit.Theme
	idx     *Index
	hooks   Hooks
	cosmic  bool
	home    string
	ctl     launcher.Controls
	scheme  scheme
	upd     updates
	ctlBusy atomic.Bool
	drawMu  sync.Mutex
	current atomic.Pointer[gioWindow]
	// win is the window kept between Shows where the driver can unmap it
	// (persistent); nil before the first Show and after it is destroyed.
	winMu sync.Mutex
	win   *gioWindow
	// themeGen counts colour scheme changes; an open window takes the new
	// palette when it sees a new count (freshPalette).
	themeGen atomic.Uint64
}

// newGioHost reads the session and builds the index.
func newGioHost(session *dbus.Conn) *gioHost {
	home, _ := os.UserHomeDir()
	desktop := sessionDesktop(os.ReadFile, os.Getenv)
	cosmic := desktop == "cosmic"
	live := isLive()
	h := &gioHost{session: session, th: guikit.NewTheme(), idx: &Index{}, cosmic: cosmic, home: home}
	h.idx.Changed = h.invalidate
	// On COSMIC too: the palette comes from the theme files there, but the
	// portal says when they change, as when Dark style is switched from
	// the open launcher.
	h.scheme.follow(session, h.themeChanged)

	var ctl launcher.Controls
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sengu-launcher: the system bus: %v\n", err)
	} else {
		ctl = launcher.NewControls(sys, session, appearance.ExecRunner{}, desktop, home)
	}
	h.ctl, h.upd.sys = ctl, sys
	icons := launcher.NewIcons(os.Getenv)
	h.hooks = Hooks{
		Controls: ctl,
		Run: func(c launcher.Command) error {
			return startDetached(commandArgv(c, desktop), c.Dir)
		},
		Recent: launcher.OpenRecent(""),
		Icons:  newIconCache(icons.Load, h.invalidate),
		Cosmic: cosmic,
	}

	dirs := launcher.AppDirs(os.Getenv)
	apps, _ := launcher.LoadApps(dirs, os.Getenv("XDG_CURRENT_DESKTOP"))
	var cs []launcher.Control
	if ctl != nil {
		cs = ctl.List()
	}
	h.idx.Update(func(d *Data) {
		d.Apps = apps
		d.Actions = launcher.Actions(menuList(), live)
		d.Settings = launcher.SettingsFor(live, cosmic)
		d.Controls = cs
		d.Live = live
	})
	go func() {
		if cat, err := flatpak.New().LoadCatalog(); err == nil {
			h.idx.Update(func(d *Data) { d.Catalog = cat })
		}
	}()
	h.upd.refresh(h.postUpdate)
	go watchApps(dirs, func() {
		// A new app (a Flatpak installed from the launcher) brings its
		// icon: list the icon themes again and retry the misses before the
		// new entries are drawn.
		icons.Reset()
		h.hooks.Icons.forgetMisses()
		apps, _ := launcher.LoadApps(dirs, os.Getenv("XDG_CURRENT_DESKTOP"))
		h.idx.Update(func(d *Data) { d.Apps = apps })
	})
	return h
}

// invalidate redraws the open window, if any.
func (h *gioHost) invalidate() {
	if w := h.current.Load(); w != nil {
		w.w.Invalidate()
	}
}

// themeChanged notes a new colour scheme: the open window takes the new
// palette at its next frame. COSMIC can write the theme files a moment
// after the portal's signal, so on COSMIC it looks once more 300 ms later.
func (h *gioHost) themeChanged() {
	h.themeGen.Add(1)
	h.invalidate()
	if h.cosmic {
		time.AfterFunc(300*time.Millisecond, func() {
			h.themeGen.Add(1)
			h.invalidate()
		})
	}
}

// freshPalette gives the running theme's palette when the colour scheme
// changed since *seen, and records the change as seen.
func (h *gioHost) freshPalette(seen *uint64) (guikit.Palette, bool) {
	g := h.themeGen.Load()
	if g == *seen {
		return guikit.Palette{}, false
	}
	*seen = g
	return h.palette(), true
}

// postUpdate stores a fresh update row; the index redraws the window.
func (h *gioHost) postUpdate(r *launcher.Result) {
	h.idx.Update(func(d *Data) { d.Update = r })
}

// refresh reloads the switches and the update row in the background, one
// load of each at a time. It never blocks.
func (h *gioHost) refresh() {
	if h.ctl != nil && h.ctlBusy.CompareAndSwap(false, true) {
		go func() {
			defer h.ctlBusy.Store(false)
			list := h.ctl.List()
			h.idx.Update(func(d *Data) { d.Controls = list })
		}()
	}
	h.upd.refresh(h.postUpdate)
}

// prepare is the part of a Show that is not the window: it clears the
// status, starts the refresh and picks the palette. It makes no bus call,
// so a stuck portal or sengu-updated cannot hold a Show.
func (h *gioHost) prepare() guikit.Palette {
	h.idx.Update(func(d *Data) { d.Status = "" })
	h.refresh()
	return h.palette()
}

// open shows a fresh launcher. The first Show makes the window; where
// the driver can unmap it (the Wayland build), later Shows map that same
// window again, which takes one round trip instead of a new connection,
// GPU context and first frame, so the keys typed right after Super+Esc
// reach the launcher instead of the window that had the focus.
func (h *gioHost) open(d *daemon) window {
	u := newUI(h.th, h.prepare(), h.idx, h.hooks)
	u.animate = h.animate()
	h.winMu.Lock()
	defer h.winMu.Unlock()
	if h.win != nil {
		if s := h.win.show(u); s != nil {
			return s
		}
	}
	gw := &gioWindow{w: new(app.Window), host: h}
	h.win = gw
	h.current.Store(gw)
	s := gw.show(u)
	go gw.run(h, d)
	return s
}

// prewarm makes the window without showing it: its connection, GPU
// context and fonts are ready before the first Show, which then only maps
// it. Only where the driver can unmap a window (persistentWindow).
func (h *gioHost) prewarm(d *daemon) {
	h.winMu.Lock()
	defer h.winMu.Unlock()
	if h.win != nil {
		return
	}
	gw := &gioWindow{w: new(app.Window), host: h}
	// Drawn once while hidden, never shown: the first Show then finds
	// its shaders, glyphs and icons ready.
	gw.warm = newUI(h.th, h.palette(), h.idx, h.hooks)
	h.win = gw
	h.current.Store(gw)
	go gw.run(h, d)
}

// forget drops gw as the kept window once it is destroyed.
func (h *gioHost) forget(gw *gioWindow) {
	h.winMu.Lock()
	if h.win == gw {
		h.win = nil
	}
	h.winMu.Unlock()
	h.current.CompareAndSwap(gw, nil)
}

// palette is the running theme's: COSMIC's on COSMIC, else Sengu's day
// or night palette from the portal's last known colour scheme.
func (h *gioHost) palette() guikit.Palette {
	if h.cosmic {
		return guikit.CosmicPalette(cosmictheme.Load(cosmictheme.Dirs(os.Getenv, h.home), os.ReadFile))
	}
	return guikit.SenguPalette(h.scheme.dark())
}

// animate says whether the opening motion plays: not with
// SENGU_REDUCED_MOTION=1, nor on COSMIC with the window effects off.
func (h *gioHost) animate() bool {
	if os.Getenv("SENGU_REDUCED_MOTION") == "1" {
		return false
	}
	if !h.cosmic {
		return true
	}
	c := cosmicconfig.Context{Name: "io.kairos.Sengu.Effects", Version: "v1", Home: h.home,
		SystemDirs: []string{"/usr/share/cosmic"}}
	raw, _, err := c.Read("enabled")
	if err != nil {
		return true
	}
	on, ok := cosmicconfig.Bool(strings.TrimSpace(raw))
	return !ok || on
}

// gioWindow is the launcher's window and its event loop. In the Wayland
// build it outlives a Show: hiding unmaps it and the next Show maps it
// again. In the stock build hiding closes it, as each Show then makes a
// new one.
type gioWindow struct {
	w    *app.Window
	host *gioHost
	// mu guards cmds, gen, dead and abandoned.
	mu sync.Mutex
	// cmds are the Shows and Hides the loop has not taken yet.
	cmds []winCmd
	gen  uint64
	dead bool
	// abandoned: the daemon gave the window up (wedged), as its loop did
	// not take a Show in time. If the loop ever runs again, it closes the
	// window without showing it.
	abandoned bool
	// warm is the UI prewarm draws in the first frame while hidden;
	// only run touches it after it starts.
	warm *UI
}

// winCmd is a Show (ui set) or a Hide of the Show s, for the loop.
type winCmd struct {
	ui *UI
	s  *shown
}

// shown is one Show of the window: the daemon's window for that Show. A
// Hide or a close report names the Show it is about, so one that comes
// late never hides or ends a newer Show.
type shown struct {
	gw  *gioWindow
	gen uint64
}

// close asks the event loop to hide this Show, if it is still the one on
// screen.
func (s *shown) close() { s.gw.post(winCmd{s: s}) }

// wedged gives the window up: the daemon opens a new one, and this one
// closes if its loop ever runs again.
func (s *shown) wedged() {
	gw := s.gw
	gw.mu.Lock()
	gw.dead, gw.abandoned = true, true
	gw.mu.Unlock()
	if gw.host != nil {
		gw.host.forget(gw)
	}
	gw.w.Invalidate()
}

// show hands the loop a new Show with u in it; nil when the window is
// being destroyed and a new one must be made.
func (gw *gioWindow) show(u *UI) *shown {
	gw.mu.Lock()
	if gw.dead {
		gw.mu.Unlock()
		return nil
	}
	gw.gen++
	s := &shown{gw: gw, gen: gw.gen}
	gw.mu.Unlock()
	gw.post(winCmd{ui: u, s: s})
	return s
}

// markDead makes later Shows ask for a new window.
func (gw *gioWindow) markDead() {
	gw.mu.Lock()
	gw.dead = true
	gw.mu.Unlock()
}

// post queues c and wakes the loop. It never blocks, even when the loop
// is stuck: the loop takes the queue after every event.
func (gw *gioWindow) post(c winCmd) {
	gw.mu.Lock()
	gw.cmds = append(gw.cmds, c)
	gw.mu.Unlock()
	gw.w.Invalidate()
}

// takeAll empties the queue and returns what it held, oldest first.
func (gw *gioWindow) takeAll() []winCmd {
	gw.mu.Lock()
	defer gw.mu.Unlock()
	cs := gw.cmds
	gw.cmds = nil
	return cs
}

// isAbandoned says the daemon gave the window up.
func (gw *gioWindow) isAbandoned() bool {
	gw.mu.Lock()
	defer gw.mu.Unlock()
	return gw.abandoned
}

// run is the window's event loop. Only this goroutine touches the window:
// setInputRegion and setVisible use the Wayland connection directly.
func (gw *gioWindow) run(h *gioHost, d *daemon) {
	w := gw.w
	// The transparent surface is chosen when the EGL context is made, so
	// its options come in the first Option call.
	opts := append(surfaceOptions(),
		app.Title("Sengu"),
		app.Size(unit.Dp(windowW), unit.Dp(windowH)),
		app.MinSize(unit.Dp(windowW), unit.Dp(windowH)),
		app.MaxSize(unit.Dp(windowW), unit.Dp(windowH)),
		app.Decorated(false))
	w.Option(opts...)
	var ops op.Ops
	var (
		u   *UI
		cur *shown // the Show on screen; nil while hidden or closing
		// focused: the current Show had the keyboard focus. mapped: the
		// window is on screen (false once hidden, until a Show maps it).
		focused, mapped, closing bool
		// started: the first event came, so the driver exists.
		started bool
		// unacked is the Show to acknowledge (d.shown) once its frame
		// is on screen.
		unacked *shown
		// fitted is the panel size fitWindow last gave the window.
		fitted image.Point
		seen   uint64
	)
	// hideWith ends the current Show: report tells the daemon now, not
	// when the window is gone, so a Super+Esc in between opens a new
	// Show instead of closing this one again. Then the window unmaps, or
	// closes where the driver cannot unmap.
	hideWith := func(report func(window)) {
		if cur == nil {
			return
		}
		report(cur)
		cur = nil
		if canHide(w) {
			setVisible(w, false)
			mapped = false
			return
		}
		gw.markDead()
		closing = true
		w.Perform(system.ActionClose)
	}
	hide := func() { hideWith(d.closed) }
	take := func(c winCmd) {
		if c.ui == nil {
			if c.s == cur {
				hide()
			}
			return
		}
		if closing {
			// Queued before the window chose to close: the daemon's
			// next Show makes a new window (show sees it dead).
			d.closed(c.s)
			return
		}
		u, cur = c.ui, c.s
		if started {
			// A window kept between Shows: acknowledged once the
			// frame of this Show is presented, so a map that never
			// draws (no configure, a swap that never returns) is
			// seen by the daemon's watchdog.
			unacked = cur
		} else {
			// A new window: its first frame (connection, GPU
			// context, fonts) may take longer than the watchdog
			// allows on a slow GPU; its loop running is enough.
			d.shown(cur)
		}
		focused = false
		seen = h.themeGen.Load()
		if !mapped {
			mapped = true
			setVisible(w, true)
		}
		w.Invalidate()
	}
	for {
		e := w.Event()
		cmds := gw.takeAll()
		if !closing && gw.isAbandoned() {
			// The daemon gave this window up and shows a new one: close
			// it without showing what it queued, nor reporting the Show
			// on screen (the daemon moved on).
			cur, unacked = nil, nil
			closing = true
			w.Perform(system.ActionClose)
		}
		for _, c := range cmds {
			take(c)
		}
		if !started {
			started = true
			if cur == nil {
				// Made by prewarm, with no Show yet: unmap before the
				// first frame, so it never appears.
				setVisible(w, false)
			}
		}
		switch e := e.(type) {
		case app.DestroyEvent:
			gw.markDead()
			h.forget(gw)
			if e.Err != nil {
				fmt.Fprintf(os.Stderr, "sengu-launcher: %v\n", e.Err)
			}
			if cur != nil {
				d.closed(cur)
			}
			// Shows queued before it died: the daemon makes a new window.
			for _, c := range gw.takeAll() {
				if c.ui != nil {
					d.closed(c.s)
				}
			}
			return
		case *app.ClosingEvent:
			// The compositor asked to close the window (a close key): a
			// window that can unmap only hides, so the next Super+Esc is
			// as fast as ever.
			if canHide(w) && !closing {
				e.Abort()
				hide()
			}
		case app.ConfigEvent:
			// A click beside the panel, or another window, takes the
			// focus: hide. Only after this Show had it.
			if cur == nil {
				continue
			}
			if e.Config.Focused {
				focused = true
			} else if focused {
				hideWith(d.lostFocus)
			}
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			if cur != nil && u != nil {
				if p, ok := h.freshPalette(&seen); ok {
					u.pal = p
				}
				h.drawMu.Lock()
				u.Layout(gtx)
				h.drawMu.Unlock()
				// Before Frame: the Wayland driver applies the region at
				// once, so the panel is the window geometry in the same
				// commit as the buffer. Set after the first frame, the
				// compositor would place the whole transparent surface
				// when the window maps (sway centred it, then kept its
				// corner for the panel's: 32 px left and too high).
				setInputRegion(w, u.Panel())
				fitWindow(w, gtx.Metric, u.Panel().Size(), &fitted)
			} else if gw.warm != nil {
				// The hidden window's one frame (prewarm): drawn, not
				// shown.
				h.drawMu.Lock()
				gw.warm.Layout(gtx)
				h.drawMu.Unlock()
				gw.warm = nil
			}
			e.Frame(gtx.Ops)
			if unacked != nil && unacked == cur {
				d.shown(cur)
				unacked = nil
			}
			if cur != nil && u.Closed() {
				hide()
			}
		}
	}
}

// menuList is `sengu-menu --list`: the entries this session has.
func menuList() []byte {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sengu-menu", "--list").Output()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sengu-launcher: sengu-menu --list: %v\n", err)
	}
	return out
}

// watchApps calls changed once a burst of changes in the applications
// directories settles: one inotify watch per directory that exists, and no
// timer until something changes.
func watchApps(dirs []string, changed func()) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	const mask = unix.IN_CLOSE_WRITE | unix.IN_MOVED_TO | unix.IN_MOVED_FROM | unix.IN_CREATE | unix.IN_DELETE
	n := 0
	for _, d := range dirs {
		if real, err := filepath.EvalSymlinks(d); err == nil {
			if _, err := unix.InotifyAddWatch(fd, real, mask); err == nil {
				n++
			}
		}
	}
	if n == 0 {
		return
	}
	buf := make([]byte, 8192)
	var pending atomic.Bool
	for {
		if _, err := unix.Read(fd, buf); err != nil {
			if err == unix.EINTR {
				continue
			}
			return
		}
		if pending.CompareAndSwap(false, true) {
			time.AfterFunc(500*time.Millisecond, func() {
				pending.Store(false)
				changed()
			})
		}
	}
}
