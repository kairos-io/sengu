package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os/exec"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// fakeBackend is a desktop with a fixed window list.
type fakeBackend struct {
	mu      sync.Mutex
	ws      []switcher.Window
	events  chan switcher.Event
	focused []string
	closed  []string
	lists   int
	// pictures, when set, is what Capture returns; otherwise Capture
	// returns a closed channel, as every backend does today.
	pictures chan switcher.Picture
	captured [][]string
	// eventErrs are the errors the next Events calls return, in turn.
	eventErrs  []error
	subscribes int
}

func newFakeBackend(ws ...switcher.Window) *fakeBackend {
	return &fakeBackend{ws: ws, events: make(chan switcher.Event, 8)}
}

func (b *fakeBackend) Windows(ctx context.Context) ([]switcher.Window, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lists++
	return append([]switcher.Window(nil), b.ws...), nil
}

func (b *fakeBackend) Events(ctx context.Context) (<-chan switcher.Event, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subscribes++
	if len(b.eventErrs) > 0 {
		err := b.eventErrs[0]
		b.eventErrs = b.eventErrs[1:]
		return nil, err
	}
	return b.events, nil
}

func (b *fakeBackend) Focus(ctx context.Context, w switcher.Window) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.focused = append(b.focused, w.ID)
	return nil
}

func (b *fakeBackend) Close(ctx context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = append(b.closed, id)
	return nil
}

func (b *fakeBackend) Capture(ctx context.Context, ids []string, maxW int) <-chan switcher.Picture {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.captured = append(b.captured, ids)
	if b.pictures != nil {
		return b.pictures
	}
	ch := make(chan switcher.Picture)
	close(ch)
	return ch
}

func (b *fakeBackend) focusedIDs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.focused...)
}

func (b *fakeBackend) listCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lists
}

// fakeWindow records the commands it gets. A wedged one never acks.
type fakeWindow struct {
	d       *daemon
	mu      sync.Mutex
	cmds    []winCmd
	wedged  bool
	dropped bool
	// noHidden: the window acks but never says it unmapped.
	noHidden bool
	// holdPresent, when set, delays each show's "first frame presented"
	// until the test closes it (a slow first frame).
	holdPresent chan struct{}
}

func (w *fakeWindow) post(c winCmd) {
	w.mu.Lock()
	w.cmds = append(w.cmds, c)
	wedged, noHidden, hold := w.wedged, w.noHidden, w.holdPresent
	w.mu.Unlock()
	if !wedged {
		go func() {
			w.d.post(msg{kind: msgAck, w: w, seq: c.seq})
			if !c.show && !noHidden {
				w.d.post(msg{kind: msgHidden, w: w, seq: c.seq})
			}
			if c.show {
				// The daemon counts only the map's: every show says
				// its frame is presented.
				if hold != nil {
					<-hold
				}
				w.d.post(msg{kind: msgPresented, w: w, seq: c.seq})
			}
		}()
	}
}

func (w *fakeWindow) drop() {
	w.mu.Lock()
	w.dropped = true
	w.mu.Unlock()
}

func (w *fakeWindow) commands() []winCmd {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]winCmd(nil), w.cmds...)
}

func (w *fakeWindow) last() (winCmd, bool) {
	cs := w.commands()
	if len(cs) == 0 {
		return winCmd{}, false
	}
	return cs[len(cs)-1], true
}

func (w *fakeWindow) isDropped() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dropped
}

// fakeHost makes fake windows; the first wedged ones never ack.
type fakeHost struct {
	mu     sync.Mutex
	wins   []*fakeWindow
	wedged int
}

func (h *fakeHost) newWindow(d *daemon) window {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := &fakeWindow{d: d, wedged: len(h.wins) < h.wedged}
	h.wins = append(h.wins, w)
	return w
}

func (h *fakeHost) windows() []*fakeWindow {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]*fakeWindow(nil), h.wins...)
}

// fakeClock is a clock the test moves by hand.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// timers keeps the daemon's timers until the test fires them. With now
// set, each timer also records when it is due, for advance.
type timers struct {
	mu  sync.Mutex
	ts  []timer
	now func() time.Time
}

type timer struct {
	d   time.Duration
	f   func()
	due time.Time
}

func (t *timers) after(d time.Duration, f func()) {
	t.mu.Lock()
	x := timer{d: d, f: f}
	if t.now != nil {
		x.due = t.now().Add(d)
	}
	t.ts = append(t.ts, x)
	t.mu.Unlock()
}

// advance moves clk by d, running the due timers one at a time in the
// order they fall due, as real time would, and giving the daemon's loop a
// moment after each to take what it posted (and arm new timers).
func (t *timers) advance(clk *fakeClock, d time.Duration) {
	end := clk.now().Add(d)
	for {
		time.Sleep(20 * time.Millisecond)
		t.mu.Lock()
		best := -1
		for i, x := range t.ts {
			if !x.due.After(end) && (best < 0 || x.due.Before(t.ts[best].due)) {
				best = i
			}
		}
		if best < 0 {
			t.mu.Unlock()
			clk.mu.Lock()
			clk.t = end
			clk.mu.Unlock()
			return
		}
		x := t.ts[best]
		t.ts = append(t.ts[:best:best], t.ts[best+1:]...)
		t.mu.Unlock()
		clk.mu.Lock()
		if x.due.After(clk.t) {
			clk.t = x.due
		}
		clk.mu.Unlock()
		x.f()
	}
}

// fire runs the pending timers of duration d.
func (t *timers) fire(d time.Duration) int {
	t.mu.Lock()
	var run []func()
	keep := t.ts[:0]
	for _, x := range t.ts {
		if x.d == d {
			run = append(run, x.f)
		} else {
			keep = append(keep, x)
		}
	}
	t.ts = keep
	t.mu.Unlock()
	for _, f := range run {
		f()
	}
	return len(run)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func tw(id, app, ws, out string) switcher.Window {
	return switcher.Window{ID: id, AppID: app, Title: id, Workspace: ws, Output: out}
}

// threeWindows: firefox focused, then foot, then files.
func threeWindows() []switcher.Window {
	ff := tw("f1", "firefox", "1", "DP-1")
	ff.Focused = true
	return []switcher.Window{ff, tw("f2", "firefox", "2", "DP-1"), tw("t1", "foot", "1", "DP-1"), tw("n1", "org.gnome.Nautilus", "3", "DP-1")}
}

type rig struct {
	d   *daemon
	be  *fakeBackend
	h   *fakeHost
	tm  *timers
	clk *fakeClock
	// grab is the daemon's keyboard grab (newGrabRig), kept here so the
	// test reads it without racing the daemon's loop.
	grab *keyGrab
}

// newRig runs a daemon over be with fake windows and a fake clock: the
// Wayland build's behaviour (early map, kept window) unless stock.
func newRig(t *testing.T, be *fakeBackend, stock bool) *rig {
	t.Helper()
	r := &rig{be: be, h: &fakeHost{}, tm: &timers{}, clk: &fakeClock{t: time.Unix(1000, 0)}}
	r.tm.now = r.clk.now
	r.d = newDaemon(be, r.h)
	r.d.now = r.clk.now
	r.d.after = r.tm.after
	r.d.earlyMap, r.d.keep = !stock, !stock
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go r.d.run(ctx)
	return r
}

// win is the n-th window made, once it exists.
func (r *rig) win(t *testing.T, n int) *fakeWindow {
	t.Helper()
	waitFor(t, "window", func() bool { return len(r.h.windows()) > n })
	return r.h.windows()[n]
}

// cmdWhere waits for a command of w that matches ok.
func cmdWhere(t *testing.T, w *fakeWindow, what string, ok func(winCmd) bool) winCmd {
	t.Helper()
	var got winCmd
	waitFor(t, what, func() bool {
		for _, c := range w.commands() {
			if ok(c) {
				got = c
				return true
			}
		}
		return false
	})
	return got
}

func anyVisible(w *fakeWindow) bool {
	for _, c := range w.commands() {
		if c.show && c.visible {
			return true
		}
	}
	return false
}

// privateBus starts a dbus-daemon of its own and returns its address.
func privateBus(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not installed")
	}
	cmd := exec.Command(bin, "--session", "--nofork", "--print-address")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(addr)
}

func dial(t *testing.T, addr string) *dbus.Conn {
	t.Helper()
	c, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// Next on the bus begins a session on the previous app and maps the
// window at once with the empty frame, which takes the keyboard.
func TestBusNextBeginsSession(t *testing.T) {
	addr := privateBus(t)
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	owner := dial(t, addr)
	if err := export(owner, r.d); err != nil {
		t.Fatal(err)
	}
	if owned, err := claim(owner); err != nil || !owned {
		t.Fatalf("claim: %v %v", owned, err)
	}
	caller := dial(t, addr)
	call := caller.Object(busName, busPath).CallWithContext(context.Background(), busIface+".Next", dbus.FlagNoAutoStart)
	if call.Err != nil {
		t.Fatal(call.Err)
	}
	w := r.win(t, 0)
	c := cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	if c.visible {
		t.Fatal("the first map drew the panel; want the empty frame")
	}
	if c.view.sel != (switcher.Selection{App: 1}) || len(c.view.apps) != 3 || c.view.apps[1].ID != "foot" {
		t.Fatalf("view: sel %+v, apps %v", c.view.sel, appIDs(c.view.apps))
	}
	// A second owner is refused the name.
	other := dial(t, addr)
	if owned, err := claim(other); err != nil || owned {
		t.Fatalf("second claim: %v %v", owned, err)
	}
	// Hide cancels: nothing is focused and the window unmaps.
	if err := caller.Object(busName, busPath).Call(busIface+".Hide", dbus.FlagNoAutoStart).Err; err != nil {
		t.Fatal(err)
	}
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("Hide focused %v", got)
	}
}

func appIDs(apps []switcher.App) []string {
	var out []string
	for _, a := range apps {
		out = append(out, a.ID)
	}
	return out
}

// Alt released at 80 ms: the previous app is focused and the panel was
// never drawn, not even when the tick comes late.
func TestQuickTapNeverMapsVisible(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.clk.add(80 * time.Millisecond)
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyAlt, Release: true}})
	waitFor(t, "focus", func() bool { return len(r.be.focusedIDs()) == 1 })
	if got := r.be.focusedIDs(); !reflect.DeepEqual(got, []string{"t1"}) {
		t.Fatalf("focused %v, want the previous app's window t1", got)
	}
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
	r.clk.add(40 * time.Millisecond)
	r.tm.fire(switcher.QuickTap)
	time.Sleep(20 * time.Millisecond)
	if anyVisible(w) {
		t.Fatalf("the panel was drawn: %+v", w.commands())
	}
	if c, _ := w.last(); c.show {
		t.Fatal("the window is mapped after the session")
	}
}

// The window gets the keyboard after Alt is already up: the selection is
// committed. An unknown modifier state commits nothing.
func TestFocusInWithAltUpCommits(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.d.post(msg{kind: msgFocusIn})
	r.d.post(msg{kind: msgFocusIn, altKnown: true, altDown: true})
	time.Sleep(20 * time.Millisecond)
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v with Alt down or unknown", got)
	}
	r.d.post(msg{kind: msgFocusIn, altKnown: true})
	waitFor(t, "focus", func() bool { return len(r.be.focusedIDs()) == 1 })
	if got := r.be.focusedIDs(); got[0] != "t1" {
		t.Fatalf("focused %v", got)
	}
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
}

// The panel maps with the icon; a picture taken before the map that lands
// later replaces it in the next frame.
func TestCaptureLandsAfterMap(t *testing.T) {
	be := newFakeBackend(threeWindows()...)
	be.pictures = make(chan switcher.Picture, 1)
	r := newRig(t, be, false)
	taken := r.clk.now()
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.clk.add(switcher.QuickTap)
	r.tm.fire(switcher.QuickTap)
	c := cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.show && c.visible })
	if len(c.view.pics) != 0 {
		t.Fatalf("pictures before any capture: %v", c.view.pics)
	}
	be.mu.Lock()
	asked := be.captured
	be.mu.Unlock()
	if len(asked) != 1 || len(asked[0]) != 4 {
		t.Fatalf("capture asked for %v, want the 4 windows", asked)
	}
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	be.pictures <- switcher.Picture{WindowID: "t1", Img: img, At: taken}
	c = cmdWhere(t, w, "a frame with the picture", func(c winCmd) bool { return c.show && c.view.pics["t1"] != nil })
	if c.view.pics["t1"] != image.Image(img) || !c.visible {
		t.Fatalf("frame %+v", c)
	}
	// It stays for the next session, and goes with its window.
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyEsc}})
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
	n := len(w.commands())
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "second session", func() bool { return len(w.commands()) > n })
	if c, _ := w.last(); c.view.pics["t1"] == nil {
		t.Fatal("the snapshot was not kept for the next session")
	}
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyEsc}})
	be.mu.Lock()
	be.ws = be.ws[:2]
	be.mu.Unlock()
	be.events <- switcher.Event{Kind: switcher.EvClose, Window: switcher.Window{ID: "t1"}}
	waitFor(t, "relist", func() bool { return be.listCount() >= 4 })
	n = len(w.commands())
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "third session", func() bool { return len(w.commands()) > n })
	if c, _ := w.last(); len(c.view.pics) != 0 {
		t.Fatalf("a closed window's picture is kept: %v", c.view.pics)
	}
}

// A window whose loop does not take the map within windowWedgeTimeout is
// dropped and a new one gets the map.
func TestShowNotHandledRestartsWindow(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.h.wedged = 1
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	first := r.win(t, 0)
	cmdWhere(t, first, "the first map", func(c winCmd) bool { return c.show })
	waitFor(t, "the watchdog", func() bool { return r.tm.fire(windowWedgeTimeout) > 0 })
	second := r.win(t, 1)
	if !first.isDropped() {
		t.Fatal("the wedged window was not dropped")
	}
	cmdWhere(t, second, "the map on the new window", func(c winCmd) bool { return c.show })
	// The new window acks: its watchdog changes nothing.
	time.Sleep(20 * time.Millisecond)
	r.tm.fire(windowWedgeTimeout)
	time.Sleep(20 * time.Millisecond)
	if n := len(r.h.windows()); n != 2 || second.isDropped() {
		t.Fatalf("%d windows, second dropped %v", n, second.isDropped())
	}
}

// The pointer over a tile or card moves the selection; a click focuses at
// once.
func TestHoverSelectsClickFocuses(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	// Not drawn yet: the pointer does nothing.
	r.d.post(msg{kind: msgHover, ref: switcher.Ref{AppID: "org.gnome.Nautilus"}})
	r.clk.add(switcher.QuickTap)
	r.tm.fire(switcher.QuickTap)
	c := cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.show && c.visible })
	if c.view.sel != (switcher.Selection{App: 1}) {
		t.Fatalf("a hover before the panel moved the selection: %+v", c.view.sel)
	}
	r.d.post(msg{kind: msgHover, ref: switcher.Ref{AppID: "org.gnome.Nautilus"}})
	cmdWhere(t, w, "hover", func(c winCmd) bool { return c.visible && c.view.sel == switcher.Selection{App: 2} })
	r.d.post(msg{kind: msgClick, ref: switcher.Ref{AppID: "firefox", WindowID: "f2"}})
	waitFor(t, "focus", func() bool { return len(r.be.focusedIDs()) == 1 })
	if got := r.be.focusedIDs(); got[0] != "f2" {
		t.Fatalf("focused %v, want f2", got)
	}
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
}

// Two outputs, the focused window on the second: the panel goes there.
func TestPanelOnFocusedOutput(t *testing.T) {
	a := tw("a1", "foot", "1", "DP-1")
	b := tw("b1", "firefox", "5", "HDMI-A-1")
	b.Focused = true
	r := newRig(t, newFakeBackend(a, b), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	c := cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	if c.view.output != "HDMI-A-1" {
		t.Fatalf("output %q, want HDMI-A-1", c.view.output)
	}
}

// The stock build (i3) cannot map a clear window: it makes the window at
// the panel's first frame and closes it at the end.
func TestStockBuildMapsAtTick(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), true)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "the tick timer", func() bool {
		r.tm.mu.Lock()
		defer r.tm.mu.Unlock()
		return len(r.tm.ts) > 0
	})
	if n := len(r.h.windows()); n != 0 {
		t.Fatalf("%d windows before the tick", n)
	}
	r.clk.add(switcher.QuickTap)
	r.tm.fire(switcher.QuickTap)
	w := r.win(t, 0)
	cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.show && c.visible })
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyAlt, Release: true}})
	waitFor(t, "dropped", w.isDropped)
	if got := r.be.focusedIDs(); !reflect.DeepEqual(got, []string{"t1"}) {
		t.Fatalf("focused %v", got)
	}
}

// W closes the selected window, Q every window of the selected app.
func TestCloseAndQuit(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginAppWindows})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyW}})
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyQ}})
	waitFor(t, "closes", func() bool {
		r.be.mu.Lock()
		defer r.be.mu.Unlock()
		return len(r.be.closed) == 3
	})
	r.be.mu.Lock()
	got := append([]string(nil), r.be.closed...)
	r.be.mu.Unlock()
	// The calls run in parallel: W's f2, then Q's f1 and f2, in any order.
	sort.Strings(got)
	if !reflect.DeepEqual(got, []string{"f1", "f2", "f2"}) {
		t.Fatalf("closed %v, want f2 (W) and f1, f2 (Q)", got)
	}
}

// No windows at all: Alt+Tab maps nothing, so no clear window is left
// holding the keyboard.
func TestNoWindowsMapsNothing(t *testing.T) {
	be := newFakeBackend()
	r := newRig(t, be, false)
	w := r.win(t, 0) // the prewarmed window
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "the list read", func() bool { return be.listCount() >= 2 })
	r.tm.fire(switcher.QuickTap)
	time.Sleep(20 * time.Millisecond)
	if cs := w.commands(); len(cs) != 0 {
		t.Fatalf("commands %+v, want none", cs)
	}
}

// The switcher's own window takes the focus under the open panel: the
// order and the selection stay as they began, also for an app focused
// before the daemon started (no focus event ever came for it) and also
// after a later list read in which no listed window is focused.
func TestOwnFocusKeepsOrder(t *testing.T) {
	n := tw("n1", "org.gnome.Nautilus", "1", "DP-1")
	f := tw("f1", "firefox", "1", "DP-1")
	f.Focused = true
	be := newFakeBackend(n, f, tw("t1", "foot", "1", "DP-1"))
	r := newRig(t, be, false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	first := cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	want := []string{"firefox", "org.gnome.Nautilus", "foot"}
	if got := appIDs(first.view.apps); !reflect.DeepEqual(got, want) || first.view.sel != (switcher.Selection{App: 1}) {
		t.Fatalf("begin: %v sel %+v", got, first.view.sel)
	}
	// The switcher now has the focus.
	sw := tw("sw", appID, "1", "DP-1")
	sw.Focused = true
	f.Focused = false
	be.mu.Lock()
	be.ws = []switcher.Window{n, f, be.ws[2], sw}
	lists := be.lists
	be.mu.Unlock()
	be.events <- switcher.Event{Kind: switcher.EvFocus, Window: sw}
	time.Sleep(20 * time.Millisecond)
	if got := be.listCount(); got != lists {
		t.Fatalf("the switcher's own focus read the list again (%d reads, was %d)", got, lists)
	}
	// A later change that does read the list: no listed window is
	// focused in it.
	be.events <- switcher.Event{Kind: switcher.EvTitle, Window: n}
	waitFor(t, "the list read", func() bool { return be.listCount() > lists })
	r.clk.add(switcher.QuickTap)
	r.tm.fire(switcher.QuickTap)
	c := cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.show && c.visible })
	if got := appIDs(c.view.apps); !reflect.DeepEqual(got, want) || c.view.sel != (switcher.Selection{App: 1}) {
		t.Fatalf("panel: %v sel %+v, want %v sel 1", got, c.view.sel, want)
	}
}

// A window that closes under the open panel takes its picture with it:
// the store drops it and the next frame no longer has it.
func TestClosedWindowPictureDropped(t *testing.T) {
	be := newFakeBackend(threeWindows()...)
	be.pictures = make(chan switcher.Picture, 1)
	r := newRig(t, be, false)
	taken := r.clk.now()
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	r.clk.add(switcher.QuickTap)
	r.tm.fire(switcher.QuickTap)
	cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.show && c.visible })
	be.pictures <- switcher.Picture{WindowID: "t1", Img: image.NewRGBA(image.Rect(0, 0, 4, 3)), At: taken}
	cmdWhere(t, w, "the picture", func(c winCmd) bool { return c.view.pics["t1"] != nil })
	be.mu.Lock()
	be.ws = []switcher.Window{be.ws[0], be.ws[1], be.ws[3]}
	be.mu.Unlock()
	n := len(w.commands())
	be.events <- switcher.Event{Kind: switcher.EvClose, Window: switcher.Window{ID: "t1", AppID: "foot"}}
	waitFor(t, "a redraw", func() bool { return len(w.commands()) > n })
	if c, _ := w.last(); c.view.pics["t1"] != nil {
		t.Fatal("the closed window's picture is still drawn")
	}
	// Nor is it in the store, for any later view.
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyEsc}})
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "second session", func() bool { c, _ := w.last(); return c.show })
	if c, _ := w.last(); len(c.view.pics) != 0 {
		t.Fatalf("pictures %v", c.view.pics)
	}
}

// A picture finished after the panel showed may have the panel in it: it
// is never drawn or kept.
func TestCaptureAfterPanelDropped(t *testing.T) {
	be := newFakeBackend(threeWindows()...)
	be.pictures = make(chan switcher.Picture, 2)
	r := newRig(t, be, false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	r.clk.add(switcher.QuickTap)
	r.tm.fire(switcher.QuickTap)
	cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.show && c.visible })
	be.pictures <- switcher.Picture{WindowID: "t1", Img: image.NewRGBA(image.Rect(0, 0, 4, 3)), At: r.clk.now()}
	// A marker picture taken before the map, sent after the late one:
	// once it is drawn, the late one was seen and refused.
	be.pictures <- switcher.Picture{WindowID: "f2", Img: image.NewRGBA(image.Rect(0, 0, 4, 3)), At: r.clk.now().Add(-switcher.QuickTap)}
	c := cmdWhere(t, w, "the marker picture", func(c winCmd) bool { return c.view.pics["f2"] != nil })
	if c.view.pics["t1"] != nil {
		t.Fatal("a picture finished under the panel was drawn")
	}
}

// A focus change takes a snapshot once things settle, at most once a
// second, and never of the switcher's own window.
func TestFocusTakesSnapshot(t *testing.T) {
	be := newFakeBackend(threeWindows()...)
	r := newRig(t, be, false)
	waitFor(t, "the first list", func() bool { return be.listCount() >= 1 })
	captures := func() int {
		be.mu.Lock()
		defer be.mu.Unlock()
		return len(be.captured)
	}
	be.events <- switcher.Event{Kind: switcher.EvFocus, Window: switcher.Window{ID: "x", AppID: appID}}
	be.events <- switcher.Event{Kind: switcher.EvFocus, Window: switcher.Window{ID: "t1", AppID: "foot"}}
	waitFor(t, "the list read", func() bool { return be.listCount() >= 2 })
	for i := 0; i < 50 && r.tm.fire(300*time.Millisecond) == 0; i++ {
		time.Sleep(2 * time.Millisecond)
	}
	waitFor(t, "a snapshot", func() bool { return captures() == 1 })
	be.mu.Lock()
	asked := be.captured[0]
	be.mu.Unlock()
	if len(asked) != 4 {
		t.Fatalf("snapshot asked for %v, want the 4 listed windows", asked)
	}
}

// fireRestore waits for the daemon to schedule the focus restore and runs
// it: restoreSettle after the window said it is hidden, or restoreDelay
// when there is no kept window to wait for.
func fireRestore(t *testing.T, r *rig) {
	t.Helper()
	waitFor(t, "the restore timer", func() bool {
		return r.tm.fire(restoreSettle)+r.tm.fire(restoreDelay) > 0
	})
}

// restoreQueued reports whether any restore timer is queued (it runs them).
func restoreQueued(r *rig) bool {
	return r.tm.fire(restoreSettle)+r.tm.fire(restoreDelay)+r.tm.fire(restoreBackstop) > 0
}

// Every way a session ends without a pick focuses the window that had the
// focus when it began (f1), after the window is hidden: niri gives the
// focus to another window when the switcher's unmaps.
func TestCancelFocusesTheWindowFocusedBefore(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(r *rig, w *fakeWindow)
	}{
		{"Esc", func(r *rig, w *fakeWindow) { r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyEsc}}) }},
		{"bus Hide", func(r *rig, w *fakeWindow) { r.d.post(msg{kind: msgHide}) }},
		{"window gone", func(r *rig, w *fakeWindow) { r.d.post(msg{kind: msgGone, w: w}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, newFakeBackend(threeWindows()...), false)
			r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
			w := r.win(t, 0)
			cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
			tc.end(r, w)
			fireRestore(t, r)
			waitFor(t, "the restoring focus", func() bool { return len(r.be.focusedIDs()) == 1 })
			if got := r.be.focusedIDs(); !reflect.DeepEqual(got, []string{"f1"}) {
				t.Fatalf("focused %v, want [f1]", got)
			}
		})
	}
}

// With the window kept, the restore comes after the hide command.
func TestCancelRestoreWaitsForTheHide(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyEsc}})
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v before the restore timer", got)
	}
}

// A pick does not restore: only the picked window is focused.
func TestPickDoesNotRestore(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyAlt, Release: true}})
	waitFor(t, "the pick", func() bool { return len(r.be.focusedIDs()) == 1 })
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
	time.Sleep(50 * time.Millisecond)
	if restoreQueued(r) {
		t.Fatal("a pick queued a restore")
	}
	if got := r.be.focusedIDs(); !reflect.DeepEqual(got, []string{"t1"}) {
		t.Fatalf("focused %v, want [t1]", got)
	}
}

// The window that was focused is closed with W in the session: nothing is
// focused by the daemon, even when the desktop still lists it.
func TestCancelAfterClosingTheFocusedWindowFocusesNothing(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginAppWindows})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	// AppWindows selects f2; move to f1, the window focused before.
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyLeft}})
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyW}})
	waitFor(t, "the close", func() bool {
		r.be.mu.Lock()
		defer r.be.mu.Unlock()
		return len(r.be.closed) == 1
	})
	r.be.mu.Lock()
	closed := r.be.closed[0]
	r.be.mu.Unlock()
	if closed != "f1" {
		t.Fatalf("closed %q, want f1", closed)
	}
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyEsc}})
	fireRestore(t, r)
	time.Sleep(50 * time.Millisecond)
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v, want nothing", got)
	}
}

// The window is gone from the desktop's list by the time the timer fires.
func TestCancelRestoreSkipsAWindowThatIsGone(t *testing.T) {
	be := newFakeBackend(threeWindows()...)
	r := newRig(t, be, false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyEsc}})
	be.mu.Lock()
	be.ws = be.ws[1:]
	be.mu.Unlock()
	be.events <- switcher.Event{Kind: switcher.EvClose}
	waitFor(t, "the list read again", func() bool { return be.listCount() >= 3 })
	fireRestore(t, r)
	time.Sleep(50 * time.Millisecond)
	if got := be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v, want nothing", got)
	}
}

// A session that began meanwhile is not disturbed by the old one's restore.
func TestCancelRestoreSkipsWhenANewSessionBegan(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyEsc}})
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "the second session's map", func() bool {
		n := 0
		for _, c := range w.commands() {
			if c.show {
				n++
			}
		}
		return n >= 2
	})
	r.tm.fire(restoreSettle)
	r.tm.fire(restoreDelay)
	time.Sleep(50 * time.Millisecond)
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v, want nothing", got)
	}
}

// The panel losing the keyboard means focus moved on purpose (a click, a
// new window, the compositor): the daemon takes nothing back.
func TestFocusOutDoesNotRestore(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.d.post(msg{kind: msgFocusOut, w: w})
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
	time.Sleep(50 * time.Millisecond)
	if restoreQueued(r) {
		t.Fatal("losing the keyboard queued a restore")
	}
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v, want nothing", got)
	}
}

// The restore waits for the window to say it unmapped: with a window that
// never does, nothing is focused until the backstop, which then focuses
// the window that had the focus.
func TestCancelRestoreWaitsForTheUnmap(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	w.mu.Lock()
	w.noHidden = true
	w.mu.Unlock()
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyEsc}})
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
	waitFor(t, "the backstop timer", func() bool { return r.tm.fire(restoreBackstop) > 0 })
	waitFor(t, "the restoring focus", func() bool { return len(r.be.focusedIDs()) == 1 })
	if got := r.be.focusedIDs(); !reflect.DeepEqual(got, []string{"f1"}) {
		t.Fatalf("focused %v, want [f1]", got)
	}
	if r.tm.fire(restoreSettle)+r.tm.fire(restoreDelay) != 0 {
		t.Fatal("a settle or bare timer was queued for a window that never unmapped")
	}
}

// liveBackend is a fake desktop that pictures any window live, as COSMIC.
type liveBackend struct{ *fakeBackend }

func (liveBackend) CapturesLive() bool { return true }

// COSMIC: a focus or workspace change takes no picture; the switcher's
// opening still does, of every listed window.
func TestLiveCaptureOnlyWhenTheSwitcherOpens(t *testing.T) {
	fb := newFakeBackend(threeWindows()...)
	r := &rig{be: fb, h: &fakeHost{}, tm: &timers{}, clk: &fakeClock{t: time.Unix(1000, 0)}}
	r.d = newDaemon(liveBackend{fb}, r.h)
	r.d.now, r.d.after = r.clk.now, r.tm.after
	r.d.earlyMap, r.d.keep = true, true
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go r.d.run(ctx)
	captures := func() int {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		return len(fb.captured)
	}
	waitFor(t, "the first list", func() bool { return fb.listCount() >= 1 })
	fb.events <- switcher.Event{Kind: switcher.EvFocus, Window: switcher.Window{ID: "t1", AppID: "foot"}}
	fb.events <- switcher.Event{Kind: switcher.EvWorkspace, Window: switcher.Window{Workspace: "2"}}
	waitFor(t, "the list read", func() bool { return fb.listCount() >= 2 })
	time.Sleep(20 * time.Millisecond)
	r.tm.fire(300 * time.Millisecond)
	r.tm.fire(snapshotDebounce)
	time.Sleep(20 * time.Millisecond)
	if n := captures(); n != 0 {
		t.Fatalf("%d captures after focus and workspace changes, want 0", n)
	}
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	waitFor(t, "the capture at open", func() bool { return captures() == 1 })
	fb.mu.Lock()
	asked := fb.captured[0]
	fb.mu.Unlock()
	if len(asked) != 4 {
		t.Fatalf("capture asked for %v, want the 4 listed windows", asked)
	}
}

// pendingTimers lists the durations of the queued timers.
func (t *timers) pending() []time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []time.Duration
	for _, x := range t.ts {
		out = append(out, x.d)
	}
	return out
}

func (b *fakeBackend) subscribeCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.subscribes
}

// Events that fail are asked for again after 1 s, 2 s, 4 s...; a backend
// that gave up for good (the COSMIC helper) is not asked again.
func TestSubscribeBacksOffAndStopsWhenTheBackendGaveUp(t *testing.T) {
	be := newFakeBackend(threeWindows()...)
	failed := errors.New("no helper yet")
	be.eventErrs = []error{failed, failed, failed, fmt.Errorf("%w: helper failed 5 times", switcher.ErrGaveUp)}
	r := newRig(t, be, false)
	for i, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second} {
		waitFor(t, fmt.Sprintf("retry %d", i+1), func() bool { return r.tm.fire(want) > 0 })
		waitFor(t, "the subscribe", func() bool { return be.subscribeCount() == i+2 })
	}
	// The fourth call says the backend gave up: no timer, no more calls.
	time.Sleep(30 * time.Millisecond)
	for _, d := range r.tm.pending() {
		if d >= time.Second && d <= subscribeMax {
			t.Fatalf("a retry timer of %v is queued after the backend gave up", d)
		}
	}
	if n := be.subscribeCount(); n != 4 {
		t.Fatalf("%d subscribes, want 4", n)
	}
}

// A window closes between the frame the user clicked on and the click:
// the click names the drawn tile by its IDs, so it focuses nothing rather
// than the neighbour that took its place.
func TestClickOnATileClosedSinceTheFrameFocusesNothing(t *testing.T) {
	be := newFakeBackend(threeWindows()...)
	r := newRig(t, be, false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.clk.add(switcher.QuickTap)
	r.tm.fire(switcher.QuickTap)
	drawn := cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.show && c.visible })
	// The user clicks foot's tile (index 1) in that frame...
	ref, ok := switcher.RefOf(drawn.view.apps, switcher.Selection{App: 1})
	if !ok || ref.AppID != "foot" {
		t.Fatalf("drawn tile 1 = %+v", ref)
	}
	// ...but foot closed first: Nautilus is index 1 now.
	be.mu.Lock()
	be.ws = []switcher.Window{be.ws[0], be.ws[1], be.ws[3]}
	be.mu.Unlock()
	n := len(w.commands())
	be.events <- switcher.Event{Kind: switcher.EvClose, Window: switcher.Window{ID: "t1", AppID: "foot"}}
	waitFor(t, "the redraw without foot", func() bool { return len(w.commands()) > n })
	r.d.post(msg{kind: msgClick, ref: ref})
	time.Sleep(50 * time.Millisecond)
	if got := be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v, want nothing", got)
	}
	if c, _ := w.last(); !c.show || !c.visible {
		t.Fatal("the click on a gone tile ended the session")
	}
}

// fireFocusWatch waits for the focus watchdog's timer and runs it.
func fireFocusWatch(t *testing.T, r *rig) {
	t.Helper()
	waitFor(t, "the focus watchdog", func() bool { return r.tm.fire(focusWatchdog) > 0 })
}

// sway gives no keyboard to a window behind a fullscreen one: the window
// maps, no focus-in ever comes, and the Alt release goes to the fullscreen
// app. The watchdog commits the selection (the previous app, as a quick
// tap), the window unmaps, and the next Alt+Tab opens a fresh session.
func TestNoFocusCommitsAndTheNextAltTabStartsAfresh(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.clk.add(switcher.QuickTap)
	r.tm.fire(switcher.QuickTap)
	cmdWhere(t, w, "the panel", func(c winCmd) bool { return c.show && c.visible })
	// A second Alt+Tab while unseen: the selection moves to the third app.
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	cmdWhere(t, w, "the step", func(c winCmd) bool { return c.visible && c.view.sel == switcher.Selection{App: 2} })
	r.clk.add(focusWatchdog)
	fireFocusWatch(t, r)
	waitFor(t, "the commit", func() bool { return len(r.be.focusedIDs()) == 1 })
	if got := r.be.focusedIDs(); !reflect.DeepEqual(got, []string{"n1"}) {
		t.Fatalf("focused %v, want the selection n1", got)
	}
	hide := cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
	if restoreQueued(r) {
		t.Fatal("the commit queued a focus restore")
	}
	// The next Alt+Tab is a new session: mapped again with the empty
	// frame on the previous app, and this time the window gets the
	// keyboard, so its own watchdog does nothing.
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	c := cmdWhere(t, w, "the second session's map", func(c winCmd) bool { return c.seq > hide.seq && c.show })
	if c.visible || c.view.sel != (switcher.Selection{App: 1}) {
		t.Fatalf("second session: visible %v sel %+v", c.visible, c.view.sel)
	}
	r.d.post(msg{kind: msgFocusIn, w: w})
	fireFocusWatch(t, r)
	time.Sleep(30 * time.Millisecond)
	if got := r.be.focusedIDs(); len(got) != 1 {
		t.Fatalf("focused %v after a watchdog of a focused window", got)
	}
	if last, _ := w.last(); !last.show {
		t.Fatal("the focused session was ended by the watchdog")
	}
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyAlt, Release: true}})
	waitFor(t, "the second commit", func() bool { return len(r.be.focusedIDs()) == 2 })
}

// A session that ended before its watchdog fires is not touched by it,
// and a new session is not ended by the old session's watchdog.
func TestFocusWatchdogOfAnOldSessionDoesNothing(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	w := r.win(t, 0)
	cmdWhere(t, w, "the empty frame", func(c winCmd) bool { return c.show })
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyEsc}})
	hide := cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	cmdWhere(t, w, "the second map", func(c winCmd) bool { return c.seq > hide.seq && c.show })
	// Only the first session's watchdog runs.
	r.tm.mu.Lock()
	var first func()
	for i, x := range r.tm.ts {
		if x.d == focusWatchdog {
			first = x.f
			r.tm.ts = append(r.tm.ts[:i:i], r.tm.ts[i+1:]...)
			break
		}
	}
	r.tm.mu.Unlock()
	if first == nil {
		t.Fatal("no focus watchdog was armed")
	}
	first()
	time.Sleep(30 * time.Millisecond)
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v", got)
	}
	if last, _ := w.last(); !last.show {
		t.Fatal("the old session's watchdog ended the new session")
	}
}

// A wedged window never takes its map, so it cannot present a frame or get
// the keyboard. Run in real time order, the wedge watchdog (1 s) replaces
// it; the focus watchdog commits nothing blind, and the new window's own
// watchdog counts from its first frame.
func TestWedgedWindowIsReplacedNotBlindCommitted(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	r.h.wedged = 1
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	first := r.win(t, 0)
	cmdWhere(t, first, "the map", func(c winCmd) bool { return c.show })
	r.tm.advance(r.clk, windowWedgeTimeout)
	second := r.win(t, 1)
	if !first.isDropped() {
		t.Fatal("the wedged window was not dropped")
	}
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v before the new window had a chance", got)
	}
	cmdWhere(t, second, "the map on the new window", func(c winCmd) bool { return c.show })
	// The new window takes the keyboard within its watchdog: the session
	// goes on and Alt's release commits.
	r.tm.advance(r.clk, focusWatchdog/2)
	r.d.post(msg{kind: msgFocusIn, w: second})
	r.tm.advance(r.clk, focusWatchdog)
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("focused %v while Alt is held", got)
	}
	if c, _ := second.last(); !c.show {
		t.Fatal("the session ended")
	}
	r.d.post(msg{kind: msgKey, key: switcher.Key{Code: switcher.KeyAlt, Release: true}})
	waitFor(t, "the commit", func() bool { return len(r.be.focusedIDs()) == 1 })
}

// A slow first frame: the window took the map at once but presents its
// first frame only after 600 ms. Nothing is committed before that, and the
// watchdog's 500 ms count from the presented frame.
func TestSlowFirstFrameDoesNotCommitEarly(t *testing.T) {
	r := newRig(t, newFakeBackend(threeWindows()...), false)
	w := r.win(t, 0) // the prewarmed window
	hold := make(chan struct{})
	w.mu.Lock()
	w.holdPresent = hold
	w.mu.Unlock()
	r.d.post(msg{kind: msgBus, begin: switcher.BeginNext})
	cmdWhere(t, w, "the map", func(c winCmd) bool { return c.show })
	r.tm.advance(r.clk, 600*time.Millisecond)
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("committed %v before the first frame was presented", got)
	}
	close(hold)
	time.Sleep(20 * time.Millisecond)
	r.tm.advance(r.clk, focusWatchdog-100*time.Millisecond)
	if got := r.be.focusedIDs(); len(got) != 0 {
		t.Fatalf("committed %v 400 ms after the first frame", got)
	}
	// Still no keyboard 500 ms after the frame: behind a fullscreen
	// window. Now it commits.
	r.tm.advance(r.clk, 100*time.Millisecond)
	waitFor(t, "the commit", func() bool { return len(r.be.focusedIDs()) == 1 })
	cmdWhere(t, w, "hide", func(c winCmd) bool { return !c.show })
}
