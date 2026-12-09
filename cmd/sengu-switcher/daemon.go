package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"time"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// windowWedgeTimeout is how long the window's event loop has to take a
// map. A window that has not taken it by then is wedged (its connection
// or GPU context hung): the daemon drops it and makes a new one, so an
// Alt+Tab never waits on a dead window.
const windowWedgeTimeout = time.Second

// backendTimeout bounds each desktop call: a hung compositor costs a stale
// list or a lost focus, never a frozen switcher.
const backendTimeout = 2 * time.Second

// listTimeout bounds the window list read before a session begins, on the
// daemon's loop: the panel's 100 ms budget allows no more.
const listTimeout = 100 * time.Millisecond

// The focus restore after a cancelled session (see scheduleRestore).
// niri picks a window to focus when the switcher's window unmaps, so the
// daemon's Focus must come after that.
//
//   - A kept window (the Wayland build) posts msgHidden once its
//     setVisible(false) has returned; the restore runs restoreSettle
//     after it. The unmap is a commit that the compositor handles when it
//     reads it, so a short margin covers the flush.
//   - With no kept window to wait for (the window is closed, or gone) the
//     restore runs restoreDelay after the session ended.
//   - restoreBackstop runs it anyway when a kept window never says it is
//     hidden (wedged), so the focus is not left on niri's pick.
const (
	restoreSettle   = 20 * time.Millisecond
	restoreDelay    = 100 * time.Millisecond
	restoreBackstop = 1500 * time.Millisecond
)

// focusWatchdog is how long a mapped switcher window may go without the
// keyboard. sway gives no focus to a window that a fullscreen window
// hides, so after Alt+Tab over a fullscreen video, game or browser the
// window never gets the keyboard, the Alt release goes to the fullscreen
// app, and without this the session would stay open, unseen, for good.
// When it fires the daemon commits the selection, as if the window had got
// the keyboard with Alt already up: the user pressed Alt+Tab to switch,
// and on sway and i3 focusing a window leaves the fullscreen one.
//
// It counts from the map's first presented frame (msgPresented), not from
// the command's post: the compositor can only give the keyboard to a
// window that is mapped, and a new window's first frame (a new
// connection, EGL and fonts on llvmpipe) can take long. A map the window
// never took is the wedge watchdog's (msgWedge), which makes a new window;
// that window arms its own focus watchdog when it presents. On i3 it is
// not armed while the daemon holds or is still taking its keyboard grab,
// which reads the keys wherever the focus is.
const focusWatchdog = 500 * time.Millisecond

// pictureW is the widest picture asked of a capture: the card at 2x.
const pictureW = 2 * cardW

// The daemon's goroutines:
//
//   - run, the loop: the only goroutine that touches the model, the
//     session and the picture store. Everything else posts a msg to it.
//   - the bus handlers (busObject) post msgBus and msgHide.
//   - the backend's event stream is read by run itself.
//   - captures run in Snapshots' goroutines (at a session's begin, and,
//     except on COSMIC, debounced after focus and workspace changes); each
//     stored picture posts msgPicture.
//   - Focus and Close calls on the backend run in goroutines of their own.
//   - the window's event loop (gioWindow.run) posts keys, focus changes,
//     pointer picks, acks and its end; the daemon hands it a view, a
//     snapshot of the session it draws without reading the session.
//   - timers (the quick-tap tick, the wedge and focus watchdogs) post when
//     they fire.
//   - on i3, the keyboard grab's goroutine (grab.go) posts msgGrab,
//     msgGrabKey and msgGrabLost; the loop starts and stops it.

type msgKind int

const (
	// msgBus: Next, Previous or AppWindows (begin).
	msgBus msgKind = iota
	// msgHide: the bus's Hide.
	msgHide
	// msgTick: the quick-tap timer of session sess fired.
	msgTick
	// msgKey: a key event from the window.
	msgKey
	// msgFocusIn: the window got the keyboard; altKnown says whether
	// altDown is the real modifier state.
	msgFocusIn
	// msgFocusOut: the window lost the keyboard after it had it, or the
	// compositor asked to close it.
	msgFocusOut
	// msgHover and msgClick: the pointer over a tile or card, and a
	// click on one, named by ref (IDs, not indexes: the list may have
	// changed since the window drew it).
	msgHover
	msgClick
	// msgPicture: a picture was stored.
	msgPicture
	// msgAck: the window w took the command seq.
	msgAck
	// msgWedge: the watchdog of the map seq on window w fired.
	msgWedge
	// msgGone: window w is destroyed.
	msgGone
	// msgSubscribe: subscribe to the backend's events again.
	msgSubscribe
	// msgGrab: the keyboard grab of session sess was taken (grabbed,
	// with Alt's state then) or could not be.
	msgGrab
	// msgGrabKey: a key read from the grab of session sess.
	msgGrabKey
	// msgGrabLost: the grab's X connection is gone.
	msgGrabLost
	// msgHidden: window w unmapped itself for the hide command seq.
	msgHidden
	// msgRestore: the window of cancelled session sess is hidden; focus
	// the window that had the focus when it began.
	msgRestore
	// msgFocusWatch: the focus watchdog of session sess, armed by the map
	// seq, fired.
	msgFocusWatch
	// msgPresented: window w presented the first frame of the map seq.
	msgPresented
)

type msg struct {
	kind     msgKind
	begin    switcher.BeginKind
	key      switcher.Key
	altDown  bool
	altKnown bool
	ref      switcher.Ref
	w        window
	seq      uint64
	sess     uint64
	grabbed  bool
	xkey     xKey
}

// view is what the window draws: a snapshot taken on the daemon's loop.
type view struct {
	apps []switcher.App
	sel  switcher.Selection
	pics map[string]image.Image
	// output is the output of the focused window, where the panel goes.
	output string
}

// winCmd is one command for the window. show false hides it; show true
// maps it (if it is not) and draws view: the panel when visible, else the
// empty frame that only takes the keyboard.
type winCmd struct {
	seq     uint64
	show    bool
	visible bool
	view    view
}

// window is the switcher's window as the daemon sees it.
type window interface {
	// post hands the window a command. It never blocks; the window acks
	// each command with msgAck once its event loop took it.
	post(c winCmd)
	// drop closes the window without waiting for it.
	drop()
}

// host makes windows: Gio's in the program, a fake in the tests.
type host interface {
	newWindow(d *daemon) window
}

// daemon is the resident switcher.
type daemon struct {
	be    switcher.Backend
	model *switcher.Model
	host  host
	msgs  chan msg

	// now and after are the clock; tests replace them.
	now   func() time.Time
	after func(time.Duration, func())

	// earlyMap maps the window with the empty frame when a session
	// begins, so it has the keyboard for a quick Alt release. keep says
	// the window is kept (unmapped) between sessions, not closed.
	earlyMap bool
	keep     bool

	// The loop's state; only run touches it.
	sess    *switcher.Session
	sessGen uint64
	win     window
	shown   bool // the window is mapped
	visible bool // the panel is drawn
	seq     uint64
	acked   uint64 // the last command the current window took
	// snaps keeps the window pictures, in memory only, and takes them
	// only while the panel is off screen.
	snaps  *switcher.Snapshots
	events <-chan switcher.Event
	// subWait is the last wait before subscribing again (0 after a
	// subscribe that worked).
	subWait time.Duration

	// grab takes the keyboard for each session on i3 (nil elsewhere, or
	// once its connection is lost); grabbing says it was asked to,
	// grabHeld that the live session holds it.
	grab     *keyGrab
	grabbing bool
	grabHeld bool

	// before is the window that had the focus when the live session
	// began (ID "" when none); picked says the session focused a window of
	// its own; closed holds the IDs the session closed (W, Q), so the
	// daemon never focuses one that is on its way out.
	before switcher.Window
	picked bool
	closed map[string]bool
	// restoring is the session whose restore is pending (0: none), and
	// hideSeq the hide command it waits to see done.
	restoring uint64
	hideSeq   uint64

	// focusSeen says the live session's window got the keyboard; mapSeq
	// is the command that last mapped the window, and presented says the
	// window presented that map's first frame; watchSeq names the focus
	// watchdog that counts (the map that armed it); grabFailed says the
	// session's keyboard grab could not be taken, so the window reads the
	// keys.
	focusSeen  bool
	mapSeq     uint64
	presented  bool
	watchSeq   uint64
	grabFailed bool
}

// excluded are the app IDs the switcher never lists: itself and the
// launcher.
var excluded = []string{appID, "sengu-launcher"}

// isExcluded reports whether the switcher never lists this app ID.
func isExcluded(id string) bool {
	for _, x := range excluded {
		if x == id {
			return true
		}
	}
	return false
}

// snapshotDebounce: at most one picture-taking per second on focus and
// workspace changes.
const snapshotDebounce = time.Second

func newDaemon(be switcher.Backend, h host) *daemon {
	d := &daemon{
		be:    be,
		model: switcher.NewModel(excluded),
		host:  h,
		msgs:  make(chan msg, 256),
		now:   time.Now,
		after: func(d time.Duration, f func()) { time.AfterFunc(d, f) },
	}
	d.snaps = switcher.NewSnapshots(func(ctx context.Context, ids []string) <-chan switcher.Picture {
		return be.Capture(ctx, ids, pictureW)
	}, snapshotDebounce)
	// Through the fields, so a test's clock and timers apply.
	d.snaps.Now = func() time.Time { return d.now() }
	d.snaps.After = func(t time.Duration, f func()) { d.after(t, f) }
	d.snaps.OnPicture = func(string) { d.post(msg{kind: msgPicture}) }
	// COSMIC pictures any window when the switcher opens: the spec's
	// debounced snapshots on focus and workspace changes are for sway,
	// niri and i3, whose pictures are crops of the screen.
	if lc, ok := be.(switcher.LiveCapturer); ok && lc.CapturesLive() {
		d.snaps.OpenOnly = true
	}
	return d
}

// post hands m to the loop.
func (d *daemon) post(m msg) { d.msgs <- m }

// run is the loop, until ctx ends.
func (d *daemon) run(ctx context.Context) {
	d.subscribe(ctx)
	d.relist()
	d.prewarm()
	defer func() {
		if d.grab != nil {
			d.grab.close()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-d.msgs:
			d.handle(ctx, m)
		case e, ok := <-d.events:
			if !ok {
				// The compositor went away or restarted: try again.
				d.events = nil
				d.after(time.Second, func() { d.post(msg{kind: msgSubscribe}) })
				continue
			}
			d.event(e)
		}
	}
}

// prewarm makes the kept window ahead of the first Alt+Tab, so a session
// only maps a window that is ready.
func (d *daemon) prewarm() {
	if d.keep && d.win == nil {
		d.win = d.host.newWindow(d)
		d.acked = 0
	}
}

// subscribeMax bounds the wait between two tries to subscribe to the
// backend's events, which doubles from a second after each failure.
const subscribeMax = 30 * time.Second

// subscribe starts the backend's event stream. A failure tries again
// later, waiting twice as long each time up to subscribeMax; a backend that
// gave up for good (switcher.ErrGaveUp: the COSMIC helper failed too often)
// is not asked again, so the log does not fill with the same error.
func (d *daemon) subscribe(ctx context.Context) {
	ch, err := d.be.Events(ctx)
	if err != nil {
		if errors.Is(err, switcher.ErrGaveUp) {
			fmt.Fprintf(os.Stderr, "sengu-switcher: desktop events: %v; not trying again\n", err)
			return
		}
		d.subWait = min(max(2*d.subWait, time.Second), subscribeMax)
		fmt.Fprintf(os.Stderr, "sengu-switcher: desktop events: %v; trying again in %v\n", err, d.subWait)
		d.after(d.subWait, func() { d.post(msg{kind: msgSubscribe}) })
		return
	}
	d.subWait = 0
	d.events = ch
}

// relist reads the window list again. The sway and i3 backend reports a
// move as a workspace event without its destination, and niri does not
// report layout changes, so the list is read whole rather than patched
// from events.
func (d *daemon) relist() {
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	defer cancel()
	ws, err := d.be.Windows(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sengu-switcher: window list: %v\n", err)
		return
	}
	d.model.SetWindows(ws)
	for _, w := range ws {
		// The desktop's focused window is the most recent one, also
		// when no focus event for it came since the daemon started (a
		// window focused before it). Without this stamp, the list read
		// after the switcher's own window takes the focus (no listed
		// window focused then) would move that app out of first place
		// under the open panel.
		if w.Focused && !isExcluded(w.AppID) {
			d.model.Focused(w.ID, d.now())
		}
	}
	// Pictures die with their window; captures ask for the listed
	// windows only, never the switcher's or the launcher's.
	var ids []string
	for _, a := range d.model.Apps() {
		for _, w := range a.Windows {
			ids = append(ids, w.ID)
		}
	}
	d.snaps.SetWindows(ids)
}

// event takes one desktop change, and the others already queued, then
// reads the list once.
func (d *daemon) event(e switcher.Event) {
	changed := false
	for {
		switch {
		case e.Kind == switcher.EvFocus && isExcluded(e.Window.AppID):
			// The switcher's own window (or the launcher) took the
			// focus: nothing listed changed, so the list is not read
			// again under the open panel.
		case e.Kind == switcher.EvFocus:
			if e.Window.ID != "" {
				d.model.Focused(e.Window.ID, d.now())
			}
			d.snaps.Event(e)
			changed = true
		default:
			// A close drops the picture; a workspace change takes
			// new ones (debounced).
			d.snaps.Event(e)
			changed = true
		}
		select {
		case next, ok := <-d.events:
			if ok {
				e = next
				continue
			}
			d.events = nil
			d.after(time.Second, func() { d.post(msg{kind: msgSubscribe}) })
		default:
		}
		break
	}
	if !changed {
		return
	}
	d.relist()
	d.settle()
}

// live reports whether a session is open.
func (d *daemon) live() bool { return d.sess != nil && !d.sess.Done() }

// handle takes one message.
func (d *daemon) handle(ctx context.Context, m msg) {
	switch m.kind {
	case msgSubscribe:
		if d.events == nil {
			d.subscribe(ctx)
			d.relist()
		}
	case msgBus:
		if d.live() {
			d.apply(d.sess.Bus(m.begin, d.now()))
		} else {
			d.begin(m.begin)
		}
	case msgHide:
		if d.live() {
			d.apply(d.sess.Key(switcher.Key{Code: switcher.KeyEsc}, d.now()))
		}
	case msgTick:
		if d.live() && m.sess == d.sessGen {
			d.apply(d.sess.Tick(d.now()))
		}
	case msgKey:
		if d.live() {
			d.apply(d.sess.Key(m.key, d.now()))
		}
	case msgFocusIn:
		// Without the real modifier state the window cannot tell an
		// Alt already released from one still held: it waits for the
		// release.
		if d.live() && (m.w == nil || m.w == d.win) {
			// Only the current window's focus counts: a late one from
			// a dropped window says nothing about the new one.
			d.focusSeen = true
		}
		if d.live() && m.altKnown {
			d.apply(d.sess.FocusIn(m.altDown, d.now()))
		}
	case msgPresented:
		if m.w == d.win && m.seq == d.mapSeq && d.shown {
			d.presented = true
			d.watchFocus()
		}
		return
	case msgFocusWatch:
		// Never while the map is not taken: a wedged window is the wedge
		// watchdog's to replace.
		if !d.live() || m.sess != d.sessGen || m.seq != d.watchSeq || d.focusSeen || !d.shown ||
			!d.presented || d.acked < d.mapSeq || !d.windowReadsKeys() {
			return
		}
		// The window never got the keyboard (on sway: a fullscreen
		// window hides it), so the Alt release went elsewhere. Commit,
		// as for a focus-in with Alt up.
		fmt.Fprintf(os.Stderr, "sengu-switcher: the panel did not get the keyboard in %v (behind a fullscreen window?): focusing the selection\n", focusWatchdog)
		d.apply(d.sess.FocusIn(false, d.now()))
	case msgFocusOut:
		// Another window took the keyboard while the switcher was
		// open: the Alt release will not come here, so cancel. Not
		// while the daemon holds the grab (i3): taking it sends the
		// focused panel a FocusOut (mode NotifyGrab, which stock Gio
		// does not tell apart), and the keys still come to the grab.
		// Focus went elsewhere on purpose (a click, a new window, the
		// compositor): the daemon does not take it back.
		if d.live() && m.w == d.win && !d.grabHeld {
			d.end(false)
		}
	case msgHover:
		if d.live() && d.visible {
			d.sess.SelectRef(m.ref)
		}
	case msgClick:
		if d.live() && d.visible {
			d.apply(d.sess.PickRef(m.ref))
		}
	case msgGrab:
		if m.sess != d.sessGen || !d.live() {
			// A session that already ended: its stop is queued behind
			// the grab and gives the keyboard back.
			return
		}
		if !m.grabbed {
			// Another program holds the keyboard: the window reads the
			// keys, as on the other desktops, and needs the focus.
			fmt.Fprintln(os.Stderr, "sengu-switcher: could not take the keyboard: the panel reads the keys")
			d.grabFailed = true
			d.watchFocus()
			return
		}
		d.grabHeld = true
		// Alt let go before the grab: the release went elsewhere.
		d.apply(d.sess.FocusIn(m.altDown, d.now()))
	case msgGrabKey:
		if m.sess != d.sessGen || !d.live() {
			return
		}
		for _, k := range xKeysOf(m.xkey) {
			if !d.live() {
				break
			}
			d.apply(d.sess.Key(k, d.now()))
		}
	case msgHidden:
		if m.w == d.win && d.restoring != 0 && m.seq == d.hideSeq {
			gen := d.restoring
			d.after(restoreSettle, func() { d.post(msg{kind: msgRestore, sess: gen}) })
		}
		return
	case msgRestore:
		d.restore(m.sess)
		return
	case msgGrabLost:
		fmt.Fprintln(os.Stderr, "sengu-switcher: the keyboard grab's X connection is gone: the panel reads the keys")
		d.grab, d.grabbing, d.grabHeld = nil, false, false
		d.watchFocus()
		return
	case msgPicture:
		// Drawn by settle, when the panel is up.
	case msgAck:
		if m.w == d.win && m.seq > d.acked {
			d.acked = m.seq
		}
		return
	case msgWedge:
		if m.w != d.win || d.acked >= m.seq || !d.shown {
			return
		}
		fmt.Fprintf(os.Stderr, "sengu-switcher: the window did not map in %v: making a new one\n", windowWedgeTimeout)
		d.win.drop()
		d.win = nil
		d.show(d.visible)
		return
	case msgGone:
		if m.w != d.win {
			return
		}
		d.win, d.shown = nil, false
		if d.live() {
			// The window died under an open session: nothing can take
			// the Alt release now.
			d.sess = nil
			d.visible = false
			d.stopGrab()
			d.scheduleRestore(false)
		}
		d.snaps.PanelHidden()
		d.prewarm()
		return
	}
	d.settle()
}

// begin opens a session: the list read again, the quick-tap timer, the
// captures, and the empty frame that takes the keyboard.
func (d *daemon) begin(kind switcher.BeginKind) {
	d.relist()
	if len(d.model.Apps()) == 0 {
		// Nothing to switch to: no window is mapped, so none can be
		// left holding the keyboard.
		return
	}
	d.before, d.picked, d.closed = switcher.Window{}, false, map[string]bool{}
	d.focusSeen, d.grabFailed = false, false
	for _, a := range d.model.Apps() {
		for _, w := range a.Windows {
			if w.Focused && d.before.ID == "" {
				d.before = w
			}
		}
	}
	d.sess = d.model.Begin(kind, d.now())
	d.sessGen++
	gen := d.sessGen
	d.after(switcher.QuickTap, func() { d.post(msg{kind: msgTick, sess: gen}) })
	if d.grab != nil {
		d.grabbing = true
		d.grab.start(gen)
	}
	// Live pictures now, before the panel maps: Snapshots drops any
	// that finish after it shows.
	d.snaps.CaptureNow()
	if d.earlyMap {
		d.show(false)
	}
}

// apply carries out the session's actions.
func (d *daemon) apply(acts []switcher.Action) {
	for _, a := range acts {
		switch a.Kind {
		case switcher.ActMap:
			d.show(true)
		case switcher.ActFocus:
			if w, ok := d.find(a.WindowID); ok {
				d.picked = true
				d.backend(func(ctx context.Context) error { return d.be.Focus(ctx, w) })
			}
		case switcher.ActClose:
			id := a.WindowID
			d.closed[id] = true
			d.backend(func(ctx context.Context) error { return d.be.Close(ctx, id) })
		case switcher.ActQuit:
			for _, app := range d.model.Apps() {
				if app.ID != a.AppID {
					continue
				}
				for _, w := range app.Windows {
					id := w.ID
					d.closed[id] = true
					d.backend(func(ctx context.Context) error { return d.be.Close(ctx, id) })
				}
			}
		}
	}
}

// backend runs a desktop call in the background, with a timeout.
func (d *daemon) backend(f func(context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), backendTimeout)
		defer cancel()
		if err := f(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "sengu-switcher: %v\n", err)
		}
	}()
}

// find is the listed window with this ID.
func (d *daemon) find(id string) (switcher.Window, bool) {
	for _, a := range d.model.Apps() {
		for _, w := range a.Windows {
			if w.ID == id {
				return w, true
			}
		}
	}
	return switcher.Window{}, false
}

// settle hides the window when the session is over, and otherwise draws
// the session again.
func (d *daemon) settle() {
	switch {
	case d.sess != nil && d.sess.Done():
		d.end(true)
	case d.live() && d.shown:
		d.redraw()
	}
}

// view is the session as the window draws it.
func (d *daemon) view() view {
	apps := d.model.Apps()
	v := view{apps: apps, sel: d.sess.Selection(), pics: map[string]image.Image{}}
	for _, a := range apps {
		for _, w := range a.Windows {
			if img, ok := d.snaps.Get(w.ID); ok {
				v.pics[w.ID] = img
			}
			if w.Focused {
				v.output = w.Output
			}
		}
	}
	if v.output == "" && len(apps) > 0 {
		v.output = apps[0].Windows[0].Output
	}
	return v
}

// show maps the window (making it when there is none) with the panel or
// the empty frame, and starts the watchdog on the map.
func (d *daemon) show(visible bool) {
	// A map, not a redraw of a mapped window: the window must get the
	// keyboard again.
	mapping := d.win == nil || !d.shown
	if d.win == nil {
		d.win = d.host.newWindow(d)
		d.acked = 0
	}
	if visible {
		d.snaps.PanelShown()
	}
	d.visible, d.shown = visible, true
	d.seq++
	seq, w := d.seq, d.win
	w.post(winCmd{seq: seq, show: true, visible: visible, view: d.view()})
	d.after(windowWedgeTimeout, func() { d.post(msg{kind: msgWedge, w: w, seq: seq}) })
	if mapping {
		// The window must get the keyboard again; the focus watchdog
		// starts when this map's first frame is presented.
		d.focusSeen, d.presented, d.mapSeq = false, false, seq
	}
}

// windowReadsKeys reports whether the session's keys come through the
// window, which then needs the focus: not while the daemon holds the i3
// keyboard grab or is still trying to take it.
func (d *daemon) windowReadsKeys() bool {
	return d.grab == nil || !d.grabbing || d.grabFailed
}

// watchFocus arms the focus watchdog for the mapped window of the live
// session, once the map's first frame is presented, when the window reads
// the keys and has not had the keyboard yet. A newer arming replaces it.
func (d *daemon) watchFocus() {
	if !d.live() || !d.shown || !d.presented || d.focusSeen || !d.windowReadsKeys() {
		return
	}
	d.watchSeq++
	gen, seq := d.sessGen, d.watchSeq
	d.after(focusWatchdog, func() { d.post(msg{kind: msgFocusWatch, sess: gen, seq: seq}) })
}

// redraw hands the window the session's new state.
func (d *daemon) redraw() {
	d.seq++
	d.win.post(winCmd{seq: d.seq, show: true, visible: d.visible, view: d.view()})
}

// end closes the session and hides the window: unmapped and kept where
// the driver can map it again, closed otherwise.
func (d *daemon) end(restore bool) {
	d.sess = nil
	d.visible = false
	d.snaps.PanelHidden()
	d.stopGrab()
	if restore {
		d.scheduleRestore(d.keep && d.win != nil && d.shown)
	}
	if d.win == nil || !d.shown {
		d.shown = false
		return
	}
	d.shown = false
	if d.keep {
		d.seq++
		d.hideSeq = d.seq
		d.win.post(winCmd{seq: d.seq})
		return
	}
	d.win.drop()
	d.win = nil
}

// scheduleRestore is the one helper every cancel path goes through (Esc,
// the bus's Hide, the window's death, a session left with nothing to
// focus). The window losing the keyboard does not: focus moved on purpose.
// A session that focused a window does not restore. Otherwise the window
// focused when the session began gets the focus again once the switcher's
// window is hidden: niri, unlike sway, gives the focus to another window
// when it unmaps. hidden says a kept window is about to be hidden and
// will say so (msgHidden); else a timer stands in.
func (d *daemon) scheduleRestore(hidden bool) {
	if d.picked || d.before.ID == "" {
		return
	}
	gen := d.sessGen
	d.restoring = gen
	wait := restoreDelay
	if hidden {
		wait = restoreBackstop
	}
	d.after(wait, func() { d.post(msg{kind: msgRestore, sess: gen}) })
}

// restore focuses the window that had the focus before session gen,
// unless a newer session began, or the window is gone or being closed
// (W or Q in the session): then nothing is focused.
func (d *daemon) restore(gen uint64) {
	if gen != d.restoring {
		return
	}
	d.restoring = 0
	if gen != d.sessGen || d.live() || d.closed[d.before.ID] {
		return
	}
	if w, ok := d.find(d.before.ID); ok {
		d.backend(func(ctx context.Context) error { return d.be.Focus(ctx, w) })
	}
}

// stopGrab gives the keyboard back, if a session took it. Every end of a
// session comes here: a commit, a cancel, a focus loss, the window's end.
func (d *daemon) stopGrab() {
	if d.grab != nil && d.grabbing {
		d.grab.stop()
	}
	d.grabbing, d.grabHeld = false, false
}
