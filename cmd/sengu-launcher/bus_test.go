package main

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/app"
	"github.com/godbus/dbus/v5"
)

// The test binary runs as sengu-launcher itself when this is set: the
// second process of TestToggleTwiceHides.
const asMainEnv = "SENGU_LAUNCHER_TEST_AS_MAIN"

func init() {
	if os.Getenv(asMainEnv) == "1" {
		os.Args = append([]string{"sengu-launcher"}, strings.Fields(os.Getenv("SENGU_LAUNCHER_TEST_ARGS"))...)
		main()
		os.Exit(0)
	}
}

// fakeHost opens windows that are only a flag, and acknowledge their
// Show at once.
type fakeHost struct {
	mu     sync.Mutex
	opened int
}

type fakeWindow struct{ d *daemon }

func (w *fakeWindow) close() { go w.d.closed(w) }

func (w *fakeWindow) wedged() {}

func (h *fakeHost) open(d *daemon) window {
	h.mu.Lock()
	h.opened++
	h.mu.Unlock()
	w := &fakeWindow{d: d}
	go d.shown(w)
	return w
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

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestToggleTwiceHides(t *testing.T) {
	addr := privateBus(t)
	owner := dial(t, addr)
	h := &fakeHost{}
	d := newDaemon(h)
	if err := export(owner, d); err != nil {
		t.Fatal(err)
	}
	if owned, err := claim(owner); err != nil || !owned {
		t.Fatalf("claim: %v %v", owned, err)
	}
	go d.run()

	caller := dial(t, addr)
	if err := toggleOwner(caller); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first Toggle to show", d.visible)
	if err := toggleOwner(caller); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second Toggle to hide", func() bool { return !d.visible() })

	// A second sengu-launcher calls Toggle on the owner and exits 0.
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), asMainEnv+"=1", "DBUS_SESSION_BUS_ADDRESS="+addr)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("second launcher: %v\n%s", err, out)
	}
	waitFor(t, "the second process's Toggle to show", d.visible)

	// --daemon exits 0 silently when the name is taken.
	cmd = exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), asMainEnv+"=1", "DBUS_SESSION_BUS_ADDRESS="+addr)
	cmd.Env = append(cmd.Env, "SENGU_LAUNCHER_TEST_ARGS=--daemon")
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("second --daemon: %v %q", err, out)
	}
	if !d.visible() {
		t.Fatal("a second --daemon toggled the window")
	}

	// Show on a shown window and Hide on a hidden one change nothing.
	_ = caller.Object(busName, busPath).Call(busIface+".Show", 0).Err
	time.Sleep(50 * time.Millisecond)
	h.mu.Lock()
	opened := h.opened
	h.mu.Unlock()
	if opened != 2 {
		t.Fatalf("opened %d windows, want 2", opened)
	}
	_ = caller.Object(busName, busPath).Call(busIface+".Hide", 0).Err
	waitFor(t, "Hide", func() bool { return !d.visible() })
}

// A window that closes itself (Esc, a launch) leaves the daemon hidden, so
// the next Toggle shows again.
func TestSelfClosedWindowToggleShows(t *testing.T) {
	h := &fakeHost{}
	d := newDaemon(h)
	go d.run()
	d.post(msg{kind: msgToggle})
	waitFor(t, "show", d.visible)
	d.mu.Lock()
	w := d.win
	d.mu.Unlock()
	d.closed(w)
	waitFor(t, "closed", func() bool { return !d.visible() })
	d.post(msg{kind: msgToggle})
	waitFor(t, "show again", d.visible)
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

// A click on COSMIC's Sengu mark takes the focus (the window closes), then
// sengu-menu sends Toggle: that Toggle must not open the launcher again.
// A Toggle later than the grace opens it as usual, and a Show always does.
func TestToggleAfterFocusLossClose(t *testing.T) {
	h := &fakeHost{}
	d := newDaemon(h)
	clk := &fakeClock{t: time.Unix(1000, 0)}
	d.now = clk.now
	go d.run()

	opened := func() int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.opened
	}
	current := func() window {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.win
	}

	d.post(msg{kind: msgToggle})
	waitFor(t, "show", d.visible)

	// Focus loss, then a Toggle 100 ms later: stays hidden.
	d.lostFocus(current())
	waitFor(t, "focus-loss close", func() bool { return !d.visible() })
	clk.add(100 * time.Millisecond)
	d.post(msg{kind: msgToggle})
	time.Sleep(20 * time.Millisecond)
	if d.visible() || opened() != 1 {
		t.Fatalf("Toggle within the grace reopened: visible %v, opened %d", d.visible(), opened())
	}
	// The grace is used up: the next Toggle opens.
	d.post(msg{kind: msgToggle})
	waitFor(t, "second Toggle opens", d.visible)

	// Focus loss, then a Toggle after the grace: opens.
	d.lostFocus(current())
	waitFor(t, "focus-loss close 2", func() bool { return !d.visible() })
	clk.add(toggleGrace)
	d.post(msg{kind: msgToggle})
	waitFor(t, "late Toggle opens", d.visible)

	// Focus loss, then a Show within the grace: opens.
	d.lostFocus(current())
	waitFor(t, "focus-loss close 3", func() bool { return !d.visible() })
	clk.add(10 * time.Millisecond)
	d.post(msg{kind: msgShow})
	waitFor(t, "Show opens", d.visible)

	// A close that is not a focus loss (Esc) leaves no grace.
	d.closed(current())
	waitFor(t, "Esc close", func() bool { return !d.visible() })
	d.post(msg{kind: msgToggle})
	waitFor(t, "Toggle after Esc opens", d.visible)
	if got := opened(); got != 5 {
		t.Fatalf("opened %d windows, want 5", got)
	}
}

// wedgeHost opens windows whose first one never acknowledges its Show,
// as a window goroutine stuck in eglSwapBuffers or waiting for a
// configure; later ones acknowledge at once.
type wedgeHost struct {
	mu   sync.Mutex
	wins []*wedgeWindow
	// all: every window is stuck, the new one too.
	all bool
}

type wedgeWindow struct {
	d *daemon
	// abandoned is set by wedged; closes counts close calls.
	mu        sync.Mutex
	abandoned bool
	closes    int
}

func (w *wedgeWindow) close() {
	w.mu.Lock()
	w.closes++
	w.mu.Unlock()
	go w.d.closed(w)
}

func (w *wedgeWindow) wedged() {
	w.mu.Lock()
	w.abandoned = true
	w.mu.Unlock()
}

func (w *wedgeWindow) state() (abandoned bool, closes int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.abandoned, w.closes
}

func (h *wedgeHost) open(d *daemon) window {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := &wedgeWindow{d: d}
	h.wins = append(h.wins, w)
	if len(h.wins) > 1 && !h.all {
		go d.shown(w)
	}
	return w
}

func (h *wedgeHost) opened() []*wedgeWindow {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]*wedgeWindow(nil), h.wins...)
}

// A Show the window does not acknowledge within windowWedgeTimeout (its
// goroutine is stuck) gives up that window and opens a new one, which
// gets the Show; a Hide then reaches the new window, not the stuck one.
func TestShowAfterWedgedWindowRestartsIt(t *testing.T) {
	h := &wedgeHost{}
	d := newDaemon(h)
	go d.run()
	start := time.Now()
	d.post(msg{kind: msgShow})
	deadline := time.Now().Add(windowWedgeTimeout + 500*time.Millisecond)
	for len(h.opened()) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("no new window %v after a Show the window did not acknowledge", time.Since(start))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if el := time.Since(start); el < windowWedgeTimeout {
		t.Errorf("gave up the window after %v, before windowWedgeTimeout", el)
	}
	wins := h.opened()
	if ab, _ := wins[0].state(); !ab {
		t.Error("the stuck window was not told it is given up")
	}
	d.mu.Lock()
	cur := d.win
	d.mu.Unlock()
	if cur != wins[1] {
		t.Fatalf("the daemon's window is %v, want the new one", cur)
	}

	// The new window acknowledged: no third window.
	time.Sleep(windowWedgeTimeout + 200*time.Millisecond)
	if n := len(h.opened()); n != 2 {
		t.Fatalf("opened %d windows, want 2", n)
	}
	d.post(msg{kind: msgHide})
	waitFor(t, "Hide", func() bool { return !d.visible() })
	if _, c := wins[1].state(); c != 1 {
		t.Errorf("the new window was closed %d times, want 1", c)
	}
	if _, c := wins[0].state(); c != 0 {
		t.Errorf("the stuck window was closed %d times, want 0", c)
	}
}

// When the new window does not acknowledge either, the daemon gives up
// instead of opening a window every second: hidden, and the next Show
// tries again.
func TestWedgedTwiceGivesUp(t *testing.T) {
	h := &wedgeHost{all: true}
	d := newDaemon(h)
	go d.run()
	d.post(msg{kind: msgShow})
	waitFor(t, "a second window", func() bool { return len(h.opened()) == 2 })
	waitFor(t, "the daemon to give up", func() bool { return !d.visible() })
	time.Sleep(windowWedgeTimeout + 200*time.Millisecond)
	wins := h.opened()
	if len(wins) != 2 {
		t.Fatalf("opened %d windows, want 2", len(wins))
	}
	for i, w := range wins {
		if ab, _ := w.state(); !ab {
			t.Errorf("window %d not given up", i)
		}
	}
	d.post(msg{kind: msgShow})
	waitFor(t, "the next Show to open", func() bool { return len(h.opened()) == 3 })
}

// post queues a command without blocking, however many the loop has not
// taken: a stuck window must not hold the daemon.
func TestPostNeverBlocks(t *testing.T) {
	gw := &gioWindow{w: new(app.Window)}
	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			gw.post(winCmd{})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("post blocked with a loop that takes nothing")
	}
	if n := len(gw.takeAll()); n != 1000 {
		t.Fatalf("queued %d commands, want 1000", n)
	}
}
