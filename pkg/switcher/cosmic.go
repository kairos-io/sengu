package switcher

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// COSMIC has no IPC socket for windows: its windows are Wayland protocols
// (ext-foreign-toplevel-list-v1 with zcosmic_toplevel_info_v1 for the list,
// zcosmic_toplevel_manager_v1 to activate and close, ext-image-copy-capture-v1
// with toplevel sources for pictures). A small Rust helper in the applets
// workspace (applets/sengu-switcher-cosmic, installed as cosmicHelper)
// speaks them and talks to this backend in JSON lines, so this package
// stays pure Go.
//
// The helper writes on stdout, one object per line:
//
//	{"ev":"window","id":"...","app_id":"...","title":"...","workspace":"...","output":"...","activated":bool,"minimized":bool}
//	{"ev":"closed","id":"..."}
//	{"ev":"ready"}       the first list is complete
//	{"ev":"picture","id":"...","w":N,"h":N,"rgba":"<base64>","at":UNIX_NS}
//	{"ev":"captured"}    the capture request in front is done
//
// A window line carries the window's whole state, new or changed. The
// helper reads requests on stdin, in order, and exits when stdin closes:
//
//	{"req":"focus","id":"..."}   unminimise if needed, then activate
//	{"req":"close","id":"..."}
//	{"req":"capture","ids":["..."],"max_w":N}
//
// Each capture request gets at most one picture per id (none for a window
// that cannot be pictured) and then one "captured" line.
//
// The backend keeps at most one capture request with the helper: one asked
// for meanwhile waits, and a newer one replaces it (the replaced one ends
// with no pictures). A helper that leaves its request unanswered for
// watchdog is taken as hung and killed, then started again like one that
// died.

// cosmicHelper is where the image installs the helper.
var cosmicHelper = "/usr/libexec/sengu-switcher-cosmic"

const (
	// cosmicMaxStarts bounds the starts of a helper that keeps dying:
	// after so many in a row that did not stay up cosmicHealthy, the
	// backend gives up.
	cosmicMaxStarts = 5
	cosmicHealthy   = 30 * time.Second
	cosmicMaxLine   = 64 << 20
	// cosmicWatchdog is twice the helper's own timeout for one capture
	// request (CAPTURE_TIMEOUT in its main.rs, 3 s).
	cosmicWatchdog = 6 * time.Second
)

// cosmicNoPicture are the app IDs never pictured: the switcher's own panel
// and the launcher.
var cosmicNoPicture = map[string]bool{"sengu-switcher": true, "sengu-launcher": true}

type cosmicBackend struct {
	helper string
	// backoff is the wait before a restart, times the starts so far.
	backoff time.Duration
	// watchdog: how long the helper may leave a capture unanswered.
	watchdog time.Duration
	logf     func(format string, a ...any)

	mu        sync.Mutex
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	running   bool
	stopped   bool
	starts    int
	startedAt time.Time
	ready     chan struct{} // closed on the running helper's "ready"
	isReady   bool
	dead      chan struct{} // closed when the running helper has exited
	wins      map[string]Window
	order     []string
	subs      map[chan Event]struct{}
	// cur is the capture request the helper is serving, next the one
	// waiting for it to end.
	cur, next *cosmicCapture
}

// cosmicCapture is one capture request waiting for its pictures.
type cosmicCapture struct {
	ch   chan Picture
	want map[string]bool
	ids  []string
	maxW int
	once sync.Once
	done chan struct{}
}

func (c *cosmicCapture) finish() {
	c.once.Do(func() {
		close(c.ch)
		close(c.done)
	})
}

// NewCosmic returns a backend for COSMIC that runs helper (the
// sengu-switcher-cosmic program) when first used, and again if it dies.
func NewCosmic(helper string) Backend {
	return &cosmicBackend{
		helper:   helper,
		backoff:  200 * time.Millisecond,
		watchdog: cosmicWatchdog,
		logf: func(format string, a ...any) {
			fmt.Fprintf(os.Stderr, "sengu-switcher: "+format+"\n", a...)
		},
		subs: map[chan Event]struct{}{},
	}
}

var errCosmicStopped = errors.New("switcher: the COSMIC helper was stopped")

// ensure starts the helper unless it runs. b.mu is held.
func (b *cosmicBackend) ensure() error {
	if b.stopped {
		return errCosmicStopped
	}
	if b.running {
		return nil
	}
	if b.starts >= cosmicMaxStarts {
		return fmt.Errorf("%w: %s failed %d times; not started again", ErrGaveUp, b.helper, b.starts)
	}
	b.starts++
	cmd := exec.Command(b.helper)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		b.logf("cannot start %s (try %d of %d): %v", b.helper, b.starts, cosmicMaxStarts, err)
		if b.starts >= cosmicMaxStarts {
			b.logf("%s: giving up", b.helper)
		}
		return err
	}
	b.cmd, b.stdin, b.running = cmd, stdin, true
	b.startedAt = time.Now()
	b.ready, b.isReady = make(chan struct{}), false
	b.dead = make(chan struct{})
	b.wins, b.order = map[string]Window{}, nil
	go b.read(cmd, stdout, b.dead)
	return nil
}

// cosmicLine is any line of the helper.
type cosmicLine struct {
	Ev        string `json:"ev"`
	ID        string `json:"id"`
	AppID     string `json:"app_id"`
	Title     string `json:"title"`
	Workspace string `json:"workspace"`
	Output    string `json:"output"`
	Activated bool   `json:"activated"`
	Minimized bool   `json:"minimized"`
	W         int    `json:"w"`
	H         int    `json:"h"`
	RGBA      string `json:"rgba"`
	At        int64  `json:"at"`
}

// read takes the helper's lines until it exits, then reaps it.
func (b *cosmicBackend) read(cmd *exec.Cmd, stdout io.Reader, dead chan struct{}) {
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), cosmicMaxLine)
	for sc.Scan() {
		received := time.Now()
		var l cosmicLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			b.logf("COSMIC helper: bad line: %v", err)
			continue
		}
		b.line(l, received)
	}
	if err := sc.Err(); err != nil {
		b.logf("COSMIC helper: %v", err)
		_ = cmd.Process.Kill()
	}
	err := cmd.Wait()
	b.died(err, dead)
}

func (b *cosmicBackend) line(l cosmicLine, received time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch l.Ev {
	case "window":
		w := Window{ID: l.ID, AppID: l.AppID, Title: l.Title, Workspace: l.Workspace,
			Output: l.Output, Focused: l.Activated, Minimized: l.Minimized}
		old, known := b.wins[l.ID]
		b.wins[l.ID] = w
		if !known {
			b.order = append(b.order, l.ID)
		}
		if !b.isReady {
			// The first list is the starting state, not changes.
			return
		}
		switch {
		case !known:
			b.emit(Event{Kind: EvNew, Window: w})
		case w.Focused && !old.Focused:
			b.emit(Event{Kind: EvFocus, Window: w})
		case w.Workspace != old.Workspace || w.Output != old.Output || w.Minimized != old.Minimized:
			b.emit(Event{Kind: EvWorkspace, Window: w})
		case w.Title != old.Title || w.AppID != old.AppID:
			b.emit(Event{Kind: EvTitle, Window: w})
		}
	case "closed":
		if _, ok := b.wins[l.ID]; !ok {
			return
		}
		delete(b.wins, l.ID)
		for i, id := range b.order {
			if id == l.ID {
				b.order = append(b.order[:i:i], b.order[i+1:]...)
				break
			}
		}
		if b.isReady {
			b.emit(Event{Kind: EvClose, Window: Window{ID: l.ID}})
		}
	case "ready":
		if !b.isReady {
			b.isReady = true
			close(b.ready)
		}
	case "picture":
		c := b.cur
		if c == nil || !c.want[l.ID] {
			return
		}
		delete(c.want, l.ID)
		img := cosmicImage(l)
		if img == nil {
			b.logf("COSMIC helper: bad picture of %s (%dx%d)", l.ID, l.W, l.H)
			return
		}
		at := received
		if l.At > 0 {
			if t := time.Unix(0, l.At); t.Before(received) {
				at = t
			}
		}
		select {
		case <-c.done:
			// Its ctx ended: the channel is closed.
			return
		default:
		}
		// Never blocks: the buffer holds one picture per id asked for.
		c.ch <- Picture{WindowID: l.ID, Img: img, At: at}
	case "captured":
		if b.cur != nil {
			b.cur.finish()
			b.cur = nil
		}
		b.sendNext()
	}
}

// cosmicImage decodes a picture line, or returns nil.
func cosmicImage(l cosmicLine) *image.RGBA {
	if l.W <= 0 || l.H <= 0 || l.W > 1<<14 || l.H > 1<<14 {
		return nil
	}
	pix, err := base64.StdEncoding.DecodeString(l.RGBA)
	if err != nil || len(pix) != l.W*l.H*4 {
		return nil
	}
	return &image.RGBA{Pix: pix, Stride: 4 * l.W, Rect: image.Rect(0, 0, l.W, l.H)}
}

// emit hands e to every subscriber; one that does not keep up loses it.
// b.mu is held.
func (b *cosmicBackend) emit(e Event) {
	for ch := range b.subs {
		select {
		case ch <- e:
		default:
			b.logf("COSMIC: event dropped, the reader is behind")
		}
	}
}

// died ends the event streams and captures of a helper that exited, and
// starts it again unless it was stopped or keeps dying.
func (b *cosmicBackend) died(err error, dead chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.running = false
	if b.stdin != nil {
		_ = b.stdin.Close()
	}
	close(dead)
	for ch := range b.subs {
		close(ch)
		delete(b.subs, ch)
	}
	for _, c := range []*cosmicCapture{b.cur, b.next} {
		if c != nil {
			c.finish()
		}
	}
	b.cur, b.next = nil, nil
	if b.stopped {
		return
	}
	if time.Since(b.startedAt) >= cosmicHealthy {
		b.starts = 0
	}
	if b.starts >= cosmicMaxStarts {
		b.logf("%s exited (%v) %d times; giving up", b.helper, err, b.starts)
		return
	}
	b.logf("%s exited (%v); starting it again", b.helper, err)
	time.AfterFunc(b.backoff*time.Duration(b.starts), func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !b.running && !b.stopped {
			_ = b.ensure()
		}
	})
}

func (b *cosmicBackend) Windows(ctx context.Context) ([]Window, error) {
	b.mu.Lock()
	if err := b.ensure(); err != nil {
		b.mu.Unlock()
		return nil, err
	}
	ready, dead := b.ready, b.dead
	b.mu.Unlock()
	select {
	case <-ready:
	case <-dead:
		return nil, fmt.Errorf("switcher: %s exited", b.helper)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Window, 0, len(b.order))
	for _, id := range b.order {
		out = append(out, b.wins[id])
	}
	return out, nil
}

func (b *cosmicBackend) Events(ctx context.Context) (<-chan Event, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ensure(); err != nil {
		return nil, err
	}
	ch := make(chan Event, 256)
	b.subs[ch] = struct{}{}
	dead := b.dead
	go func() {
		select {
		case <-ctx.Done():
		case <-dead:
			return // died closed it
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
	}()
	return ch, nil
}

// send writes one request line. b.mu is held.
func (b *cosmicBackend) send(req any) error {
	if err := b.ensure(); err != nil {
		return err
	}
	line, err := json.Marshal(req)
	if err != nil {
		return err
	}
	_, err = b.stdin.Write(append(line, '\n'))
	return err
}

type cosmicIDRequest struct {
	Req string `json:"req"`
	ID  string `json:"id"`
}

func (b *cosmicBackend) Focus(ctx context.Context, w Window) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.send(cosmicIDRequest{"focus", w.ID})
}

func (b *cosmicBackend) Close(ctx context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.send(cosmicIDRequest{"close", id})
}

// CapturesLive: COSMIC pictures any window when asked (LiveCapturer).
func (b *cosmicBackend) CapturesLive() bool { return true }

// Capture pictures the listed windows the helper knows, minimised or on
// another workspace too, through COSMIC's per-window capture: no crop, so
// no on-screen rule. Never the switcher's or the launcher's windows.
func (b *cosmicBackend) Capture(ctx context.Context, ids []string, maxW int) <-chan Picture {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := &cosmicCapture{want: map[string]bool{}, done: make(chan struct{})}
	var ask []string
	if b.running {
		for _, id := range ids {
			if w, ok := b.wins[id]; ok && !cosmicNoPicture[w.AppID] && !c.want[id] {
				c.want[id] = true
				ask = append(ask, id)
			}
		}
	}
	c.ch = make(chan Picture, len(ask))
	c.ids, c.maxW = ask, maxW
	if len(ask) == 0 || maxW <= 0 {
		c.finish()
		return c.ch
	}
	if b.next != nil {
		// Replaced before it was sent: it ends with no pictures.
		b.next.finish()
	}
	b.next = c
	b.sendNext()
	go func() {
		select {
		case <-ctx.Done():
			// A sent request stays with the helper until its
			// "captured"; its pictures are dropped.
			b.mu.Lock()
			c.finish()
			b.mu.Unlock()
		case <-c.done:
		}
	}()
	return c.ch
}

// sendNext sends the waiting capture request when the helper has none.
// b.mu is held.
func (b *cosmicBackend) sendNext() {
	if b.cur != nil || b.next == nil {
		return
	}
	c := b.next
	b.next = nil
	select {
	case <-c.done:
		return // its ctx ended while it waited
	default:
	}
	req := struct {
		Req  string   `json:"req"`
		IDs  []string `json:"ids"`
		MaxW int      `json:"max_w"`
	}{"capture", c.ids, c.maxW}
	if err := b.send(req); err != nil {
		c.finish()
		return
	}
	b.cur = c
	cmd := b.cmd
	time.AfterFunc(b.watchdog, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.cur == c && b.cmd == cmd && b.running {
			b.logf("%s left a capture unanswered for %v; killing it", b.helper, b.watchdog)
			_ = cmd.Process.Kill()
		}
	})
}

// Stop closes the helper's stdin, which ends it, and waits for it to be
// reaped (killing it after 2 s). The backend does not start it again.
func (b *cosmicBackend) Stop() error {
	b.mu.Lock()
	b.stopped = true
	running, cmd, stdin, dead := b.running, b.cmd, b.stdin, b.dead
	b.mu.Unlock()
	if !running {
		return nil
	}
	_ = stdin.Close()
	select {
	case <-dead:
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		<-dead
	}
	return nil
}
