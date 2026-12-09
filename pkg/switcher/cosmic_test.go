package switcher

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The COSMIC tests run this test binary as the helper: with
// SENGU_FAKE_COSMIC set, TestMain plays testdata/cosmic-helper.jsonl (the
// lines up to "ready", and the lines after it when SENGU_FAKE_COSMIC_EVENTS
// is set), then answers requests the way the real helper does, and appends
// every request line to the file SENGU_FAKE_COSMIC_LOG names. The fixture is
// written by hand from the helper protocol (applets/sengu-switcher-cosmic).
func TestMain(m *testing.M) {
	if os.Getenv("SENGU_FAKE_COSMIC") != "" {
		os.Exit(fakeCosmicHelper())
	}
	os.Exit(m.Run())
}

type fakeWin struct {
	Ev        string `json:"ev"`
	ID        string `json:"id"`
	AppID     string `json:"app_id"`
	Title     string `json:"title"`
	Workspace string `json:"workspace"`
	Output    string `json:"output"`
	Activated bool   `json:"activated"`
	Minimized bool   `json:"minimized"`
}

func fakeCosmicHelper() int {
	out := bufio.NewWriter(os.Stdout)
	emit := func(v any) {
		b, _ := json.Marshal(v)
		out.Write(append(b, '\n'))
		out.Flush()
	}
	logf, err := os.OpenFile(os.Getenv("SENGU_FAKE_COSMIC_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 2
	}
	defer logf.Close()
	// One "start" line per run, so a test can count restarts.
	logf.WriteString("start\n")
	data, err := os.ReadFile(os.Getenv("SENGU_FAKE_COSMIC_SCRIPT"))
	if err != nil {
		return 2
	}
	wins := map[string]*fakeWin{}
	ready := false
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if ready && os.Getenv("SENGU_FAKE_COSMIC_EVENTS") == "" {
			break
		}
		var w fakeWin
		_ = json.Unmarshal([]byte(line), &w)
		switch w.Ev {
		case "window":
			wins[w.ID] = &w
		case "closed":
			delete(wins, w.ID)
		case "ready":
			ready = true
		}
		out.WriteString(line + "\n")
		out.Flush()
	}
	// The first run dies after ready when asked to, so the backend's
	// restart is seen.
	if die := os.Getenv("SENGU_FAKE_COSMIC_DIE_ONCE"); die != "" {
		if _, err := os.Stat(die); err != nil {
			_ = os.WriteFile(die, nil, 0o600)
			return 3
		}
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		logf.WriteString(in.Text() + "\n")
		var req struct {
			Req  string   `json:"req"`
			ID   string   `json:"id"`
			IDs  []string `json:"ids"`
			MaxW int      `json:"max_w"`
		}
		if json.Unmarshal(in.Bytes(), &req) != nil {
			continue
		}
		switch req.Req {
		case "focus":
			w := wins[req.ID]
			if w == nil {
				continue
			}
			for _, o := range wins {
				if o.Activated && o != w {
					o.Activated = false
					emit(o)
				}
			}
			// As the helper does: unminimise first, then activate.
			if w.Minimized {
				w.Minimized = false
				emit(w)
			}
			w.Activated = true
			emit(w)
		case "close":
			if wins[req.ID] != nil {
				delete(wins, req.ID)
				emit(map[string]string{"ev": "closed", "id": req.ID})
			}
		case "capture":
			for _, id := range req.IDs {
				if wins[id] == nil {
					continue
				}
				// Two pixels, red then blue.
				pix := []byte{255, 0, 0, 255, 0, 0, 255, 255}
				emit(map[string]any{"ev": "picture", "id": id, "w": 2, "h": 1,
					"rgba": base64.StdEncoding.EncodeToString(pix), "at": time.Now().UnixNano()})
			}
			emit(map[string]string{"ev": "captured"})
		}
	}
	return 0
}

// fakeCosmic returns a backend running the fake helper, and the path of its
// request log.
func fakeCosmic(t *testing.T, events bool) (*cosmicBackend, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("testdata", "cosmic-helper.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "requests.log")
	t.Setenv("SENGU_FAKE_COSMIC", "1")
	t.Setenv("SENGU_FAKE_COSMIC_SCRIPT", script)
	t.Setenv("SENGU_FAKE_COSMIC_LOG", logPath)
	if events {
		t.Setenv("SENGU_FAKE_COSMIC_EVENTS", "1")
	} else {
		t.Setenv("SENGU_FAKE_COSMIC_EVENTS", "")
	}
	b := NewCosmic(exe).(*cosmicBackend)
	t.Cleanup(func() { _ = b.Stop() })
	return b, logPath
}

func requests(t *testing.T, logPath string) []string {
	t.Helper()
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "start" && l != "" {
			out = append(out, l)
		}
	}
	return out
}

func nextEvent(t *testing.T, ch <-chan Event) Event {
	t.Helper()
	select {
	case e, ok := <-ch:
		if !ok {
			t.Fatal("event stream closed")
		}
		return e
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	return Event{}
}

func TestCosmicWindowsAndEvents(t *testing.T) {
	b, _ := fakeCosmic(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := b.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The windows the helper lists before "ready" are the starting state,
	// not events; the changes after it are.
	want := []Event{
		{EvTitle, Window{ID: "tl-4", AppID: "sengu-system", Title: "Sengu System - Updates", Workspace: "1", Output: "HDMI-A-1"}},
		{EvFocus, Window{ID: "tl-2", AppID: "org.mozilla.firefox", Title: "Sengu - Mozilla Firefox", Workspace: "2", Output: "eDP-1", Focused: true}},
		{EvNew, Window{ID: "tl-5", AppID: "foot", Title: "vim main.go", Workspace: "2", Output: "eDP-1"}},
		{EvWorkspace, Window{ID: "tl-5", AppID: "foot", Title: "vim main.go", Workspace: "1", Output: "eDP-1"}},
		{EvClose, Window{ID: "tl-1"}},
	}
	for i, w := range want {
		if e := nextEvent(t, ch); !reflect.DeepEqual(e, w) {
			t.Errorf("event %d:\n got %+v\nwant %+v", i, e, w)
		}
	}
	ws, err := b.Windows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// In the order the helper first listed them; the switcher's own window
	// is listed too (the model leaves it out).
	wantWs := []Window{
		{ID: "tl-2", AppID: "org.mozilla.firefox", Title: "Sengu - Mozilla Firefox", Workspace: "2", Output: "eDP-1", Focused: true},
		{ID: "tl-3", AppID: "sengu-switcher", Title: "sengu-switcher", Workspace: "1", Output: "eDP-1"},
		{ID: "tl-4", AppID: "sengu-system", Title: "Sengu System - Updates", Workspace: "1", Output: "HDMI-A-1"},
		{ID: "tl-5", AppID: "foot", Title: "vim main.go", Workspace: "1", Output: "eDP-1"},
	}
	if !reflect.DeepEqual(ws, wantWs) {
		t.Errorf("windows:\n got %+v\nwant %+v", ws, wantWs)
	}
	cancel()
	for range ch {
	}
}

// Windows waits for the helper's first list, then answers from it.
func TestCosmicWindowsStartingState(t *testing.T) {
	b, _ := fakeCosmic(t, false)
	ws, err := b.Windows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Window{
		{ID: "tl-1", AppID: "foot", Title: "~/_git/sengu", Workspace: "1", Output: "eDP-1", Focused: true},
		{ID: "tl-2", AppID: "org.mozilla.firefox", Title: "Sengu - Mozilla Firefox", Workspace: "2", Output: "eDP-1", Minimized: true},
		{ID: "tl-3", AppID: "sengu-switcher", Title: "sengu-switcher", Workspace: "1", Output: "eDP-1"},
		{ID: "tl-4", AppID: "sengu-system", Title: "Sengu System", Workspace: "1", Output: "HDMI-A-1"},
	}
	if !reflect.DeepEqual(ws, want) {
		t.Errorf("windows:\n got %+v\nwant %+v", ws, want)
	}
}

func TestCosmicFocusRestoresMinimized(t *testing.T) {
	b, logPath := fakeCosmic(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := b.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Windows(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Focus(ctx, Window{ID: "tl-2"}); err != nil {
		t.Fatal(err)
	}
	// The helper unminimises the window, then activates it: one focus
	// event, for it, and it is listed as focused and not minimised.
	var focus Event
	for focus.Kind != EvFocus || focus.Window.ID != "tl-2" {
		focus = nextEvent(t, ch)
	}
	ws, _ := b.Windows(ctx)
	got := byID(ws)
	if w := got["tl-2"]; !w.Focused || w.Minimized {
		t.Errorf("tl-2 after focus: %+v", w)
	}
	if got["tl-1"].Focused {
		t.Error("tl-1 still focused")
	}
	if err := b.Close(ctx, "tl-4"); err != nil {
		t.Fatal(err)
	}
	for e := nextEvent(t, ch); e.Kind != EvClose; e = nextEvent(t, ch) {
	}
	want := []string{`{"req":"focus","id":"tl-2"}`, `{"req":"close","id":"tl-4"}`}
	if got := requests(t, logPath); !reflect.DeepEqual(got, want) {
		t.Errorf("requests:\n got %q\nwant %q", got, want)
	}
}

func TestCosmicPictures(t *testing.T) {
	b, logPath := fakeCosmic(t, false)
	ctx := context.Background()
	if _, err := b.Windows(ctx); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	// tl-3 is the switcher itself and "gone" is no window: neither is asked
	// for. tl-2 is minimised and still gets a picture.
	pics := map[string]Picture{}
	for p := range b.Capture(ctx, []string{"tl-1", "tl-2", "tl-3", "gone"}, 320) {
		pics[p.WindowID] = p
	}
	end := time.Now()
	if len(pics) != 2 {
		t.Fatalf("got pictures of %d windows: %v", len(pics), pics)
	}
	for _, id := range []string{"tl-1", "tl-2"} {
		p, ok := pics[id]
		if !ok {
			t.Fatalf("no picture of %s", id)
		}
		if p.Img.Bounds().Dx() != 2 || p.Img.Bounds().Dy() != 1 {
			t.Errorf("%s: size %v", id, p.Img.Bounds())
		}
		r, g, bl, a := p.Img.At(0, 0).RGBA()
		if c := (color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8), uint8(a >> 8)}); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("%s: pixel 0 %v", id, c)
		}
		r, g, bl, a = p.Img.At(1, 0).RGBA()
		if c := (color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8), uint8(a >> 8)}); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("%s: pixel 1 %v", id, c)
		}
		// At is when the helper finished the frame.
		if p.At.Before(start) || p.At.After(end) {
			t.Errorf("%s: At %v not within the capture (%v to %v)", id, p.At, start, end)
		}
	}
	want := []string{`{"req":"capture","ids":["tl-1","tl-2"],"max_w":320}`}
	if got := requests(t, logPath); !reflect.DeepEqual(got, want) {
		t.Errorf("requests:\n got %q\nwant %q", got, want)
	}
	// Nothing to picture: no request, a closed channel.
	if _, ok := <-b.Capture(ctx, []string{"tl-3"}, 320); ok {
		t.Error("picture of the switcher")
	}
}

// A helper that dies is started again, and the event stream ends so the
// daemon subscribes again.
func TestCosmicRestartsHelper(t *testing.T) {
	b, logPath := fakeCosmic(t, false)
	t.Setenv("SENGU_FAKE_COSMIC_DIE_ONCE", filepath.Join(t.TempDir(), "died"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := b.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("event from a dying helper")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event stream not closed when the helper died")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		n := strings.Count(string(readFile(t, logPath)), "start\n")
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("helper started %d times", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	ws, err := b.Windows(ctx)
	if err != nil || len(ws) != 4 {
		t.Fatalf("windows after restart: %v %v", ws, err)
	}
	if _, err := b.Events(ctx); err != nil {
		t.Fatal(err)
	}
}

// A helper that keeps dying is given up after a few tries.
func TestCosmicRestartsAreBounded(t *testing.T) {
	b := NewCosmic("/nonexistent/sengu-switcher-cosmic").(*cosmicBackend)
	b.backoff = time.Millisecond
	var logged []string
	b.logf = func(f string, a ...any) { logged = append(logged, f) }
	for i := 0; i < cosmicMaxStarts+2; i++ {
		if _, err := b.Windows(context.Background()); err == nil {
			t.Fatal("windows from a missing helper")
		}
	}
	if b.starts != cosmicMaxStarts {
		t.Errorf("tried %d starts, want %d", b.starts, cosmicMaxStarts)
	}
	if len(logged) == 0 {
		t.Error("nothing logged")
	}
}

// Stop closes the helper's pipes and reaps it.
func TestCosmicStop(t *testing.T) {
	b, _ := fakeCosmic(t, false)
	if _, err := b.Windows(context.Background()); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	cmd := b.cmd
	b.mu.Unlock()
	if err := b.Stop(); err != nil {
		t.Fatal(err)
	}
	if cmd.ProcessState == nil {
		t.Error("helper not reaped")
	}
	if _, err := b.Windows(context.Background()); err == nil {
		t.Error("windows after Stop")
	}
}

func TestDetectCosmic(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	exe, _ := os.Executable()
	old := cosmicHelper
	defer func() { cosmicHelper = old }()
	cosmicHelper = exe
	b, err := Detect(env(map[string]string{"XDG_CURRENT_DESKTOP": "COSMIC"}))
	if err != nil {
		t.Fatal(err)
	}
	if c, ok := b.(*cosmicBackend); !ok || c.helper != exe {
		t.Errorf("got %T", b)
	}
	// niri started from a COSMIC login keeps niri.
	if b, _ := Detect(env(map[string]string{"XDG_CURRENT_DESKTOP": "COSMIC", "NIRI_SOCKET": "/n"})); reflect.TypeOf(b) != reflect.TypeOf(&niriBackend{}) {
		t.Errorf("niri in COSMIC: got %T", b)
	}
	cosmicHelper = "/nonexistent/sengu-switcher-cosmic"
	if _, err := Detect(env(map[string]string{"XDG_CURRENT_DESKTOP": "COSMIC"})); err == nil {
		t.Error("COSMIC without its helper: want error")
	}
}

func readFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
