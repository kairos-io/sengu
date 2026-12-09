package switcher

import (
	"bufio"
	"context"
	"image"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// The fixtures in testdata are written by hand from the sway-ipc(7) and i3
// IPC documentation, not recorded from a live session (Task 10 records real
// ones), so they pin the documented format only.

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func byID(ws []Window) map[string]Window {
	m := map[string]Window{}
	for _, w := range ws {
		m[w.ID] = w
	}
	return m
}

func TestI3TreeToWindows(t *testing.T) {
	ws, err := windowsFromTree(readFixture(t, "sway-tree.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 5 {
		t.Fatalf("got %d windows, want 5: %+v", len(ws), ws)
	}
	m := byID(ws)
	want := map[string]Window{
		"20": {ID: "20", AppID: "foot", Title: "~/_git/sengu", Workspace: "1", Output: "eDP-1", Rect: image.Rect(0, 30, 960, 1080)},
		"23": {ID: "23", AppID: "org.mozilla.firefox", Title: "Sengu - Mozilla Firefox", Workspace: "1", Output: "eDP-1", Focused: true, Rect: image.Rect(960, 30, 1920, 1080)},
		"22": {ID: "22", AppID: "org.pulseaudio.pavucontrol", Title: "Volume Control", Workspace: "1", Output: "eDP-1", Rect: image.Rect(400, 200, 1100, 700)},
		// Xwayland: no app_id, the class stands in; rect is relative to its output.
		"24": {ID: "24", AppID: "steam", Title: "Steam", Workspace: "3", Output: "HDMI-A-1", Rect: image.Rect(80, 50, 1360, 770)},
		"30": {ID: "30", AppID: "foot", Title: "scratch term", Workspace: "__i3_scratch", Output: "__i3", Scratchpad: true, Rect: image.Rect(600, 300, 1400, 800)},
	}
	for id, w := range want {
		if !reflect.DeepEqual(m[id], w) {
			t.Errorf("window %s:\n got %+v\nwant %+v", id, m[id], w)
		}
	}
	if _, ok := m["21"]; ok {
		t.Error("split container listed as a window")
	}
}

func TestI3TreeToWindowsI3(t *testing.T) {
	ws, err := windowsFromTree(readFixture(t, "i3-tree.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 3 {
		t.Fatalf("got %d windows, want 3 (docks and content cons are not windows): %+v", len(ws), ws)
	}
	m := byID(ws)
	if _, ok := m["94000000000014"]; ok {
		t.Error("i3bar dock client listed as a window")
	}
	if w := m["94000000000021"]; w.AppID != "XTerm" || w.Workspace != "1: dev" || !w.Focused || w.Output != "eDP-1" {
		t.Errorf("tiled xterm: %+v", w)
	}
	if w := m["94000000000022"]; w.AppID != "Gnome-calculator" || w.Scratchpad {
		t.Errorf("floating calculator: %+v", w)
	}
	if w := m["94000000000040"]; !w.Scratchpad || w.Workspace != "__i3_scratch" {
		t.Errorf("scratchpad window: %+v", w)
	}
}

// fakeSocket listens on a unix socket and hands each connection to handle.
func fakeSocket(t *testing.T, handle func(c net.Conn)) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "i3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); handle(c) }()
		}
	}()
	return path
}

func TestI3EventsToEvents(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "sway-events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	sock := fakeSocket(t, func(c net.Conn) {
		typ, payload, err := i3Read(c)
		if err != nil || typ != i3Subscribe || string(payload) != `["window","workspace"]` {
			t.Errorf("subscribe: %d %q %v", typ, payload, err)
			return
		}
		_ = i3Write(c, i3Subscribe, []byte(`{"success":true}`))
		for _, l := range lines {
			et := uint32(i3EvWindow)
			if strings.Contains(l, `"current"`) {
				et = i3EvWorkspace
			}
			_ = i3Write(c, et, []byte(l))
		}
		time.Sleep(time.Second)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch, err := NewI3IPC(sock).Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []Event
	for len(got) < 5 {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("channel closed after %d events", len(got))
			}
			got = append(got, ev)
		case <-ctx.Done():
			t.Fatal("timeout")
		}
	}
	// fullscreen_mode is skipped: five events from six lines.
	kinds := []EventKind{EvFocus, EvNew, EvTitle, EvClose, EvWorkspace}
	for i, k := range kinds {
		if got[i].Kind != k {
			t.Errorf("event %d: kind %d, want %d", i, got[i].Kind, k)
		}
	}
	if w := got[0].Window; w.ID != "23" || w.AppID != "org.mozilla.firefox" || !w.Focused {
		t.Errorf("focus window: %+v", w)
	}
	if w := got[2].Window; w.ID != "31" || w.Title != "vim main.go" {
		t.Errorf("title window: %+v", w)
	}
	if w := got[4].Window; w.Workspace != "2: web" || w.Output != "eDP-1" {
		t.Errorf("workspace event: %+v", w)
	}
	cancel()
	for range ch {
	}
}

// commandServer records the RUN_COMMAND payloads it gets and answers success.
func commandServer(t *testing.T) (string, <-chan string) {
	cmds := make(chan string, 4)
	sock := fakeSocket(t, func(c net.Conn) {
		typ, payload, err := i3Read(c)
		if err != nil || typ != i3RunCommand {
			t.Errorf("command: %d %v", typ, err)
			return
		}
		cmds <- string(payload)
		_ = i3Write(c, i3RunCommand, []byte(`[{"success":true}]`))
	})
	return sock, cmds
}

func TestI3FocusCommand(t *testing.T) {
	sock, cmds := commandServer(t)
	b := NewI3IPC(sock)
	ctx := context.Background()
	if err := b.Focus(ctx, Window{ID: "23"}); err != nil {
		t.Fatal(err)
	}
	if got := <-cmds; got != "[con_id=23] focus" {
		t.Errorf("got %q", got)
	}
	if err := b.Focus(ctx, Window{ID: "30", Scratchpad: true}); err != nil {
		t.Fatal(err)
	}
	if got := <-cmds; got != "[con_id=30] scratchpad show" {
		t.Errorf("got %q", got)
	}
}

func TestI3CloseCommand(t *testing.T) {
	sock, cmds := commandServer(t)
	if err := NewI3IPC(sock).Close(context.Background(), "23"); err != nil {
		t.Fatal(err)
	}
	if got := <-cmds; got != "[con_id=23] kill" {
		t.Errorf("got %q", got)
	}
}

func TestI3CommandFailure(t *testing.T) {
	sock := fakeSocket(t, func(c net.Conn) {
		_, _, _ = i3Read(c)
		_ = i3Write(c, i3RunCommand, []byte(`[{"success":false,"error":"No matching node."}]`))
	})
	err := NewI3IPC(sock).Close(context.Background(), "9")
	if err == nil || !strings.Contains(err.Error(), "No matching node.") {
		t.Errorf("got %v", err)
	}
}

func TestI3WindowsOverSocket(t *testing.T) {
	tree := readFixture(t, "sway-tree.json")
	sock := fakeSocket(t, func(c net.Conn) {
		typ, _, _ := i3Read(c)
		if typ != i3GetTree {
			t.Errorf("type %d", typ)
		}
		_ = i3Write(c, i3GetTree, tree)
	})
	ws, err := NewI3IPC(sock).Windows(context.Background())
	if err != nil || len(ws) != 5 {
		t.Fatalf("%d windows, %v", len(ws), err)
	}
}

func TestI3CaptureClosed(t *testing.T) {
	if _, ok := <-NewI3IPC("x").Capture(context.Background(), []string{"1"}, 100); ok {
		t.Error("channel should be closed")
	}
}

func TestDetect(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if b, err := Detect(env(map[string]string{"SWAYSOCK": "/s"})); err != nil || b == nil {
		t.Errorf("sway: %v", err)
	}
	if b, err := Detect(env(map[string]string{"I3SOCK": "/s"})); err != nil || b == nil {
		t.Errorf("i3: %v", err)
	}
	if b, err := Detect(env(map[string]string{"NIRI_SOCKET": "/n"})); err != nil || b == nil {
		t.Errorf("niri: %v", err)
	} else if _, ok := b.(*niriBackend); !ok {
		t.Errorf("niri: got %T", b)
	}
	for _, m := range []map[string]string{
		{"XDG_CURRENT_DESKTOP": "COSMIC"},
		{},
	} {
		if _, err := Detect(env(m)); err == nil {
			t.Errorf("%v: want error", m)
		}
	}
}

func TestPlaceWindow(t *testing.T) {
	sock, cmds := scriptedServer(t, "i3-switcher-centred.json")
	if err := PlaceWindow(context.Background(), sock, "sengu-switcher", 510, 426); err != nil {
		t.Fatal(err)
	}
	// One list, size first; not "absolute": i3 centres on the window's output.
	if got, want := drain(cmds), []string{`[class="^sengu-switcher$"] resize set 510 px 426 px, move position center`}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := placeCommand(`a.b"c`, 1, 2); got != `[class="^a\.b\"c$"] resize set 1 px 2 px, move position center` {
		t.Errorf("escaping: %q", got)
	}
}

func TestPlaceWindowFailure(t *testing.T) {
	sock := fakeSocket(t, func(c net.Conn) {
		_, _, _ = i3Read(c)
		_ = i3Write(c, i3RunCommand, []byte(`[{"success":false,"error":"No matching node."}]`))
	})
	if err := PlaceWindow(context.Background(), sock, "x", 1, 1); err == nil {
		t.Error("want an error")
	}
}

func TestPlaceState(t *testing.T) {
	for _, c := range []struct {
		fixture string
		want    placeState
	}{
		{"i3-switcher-off.json", placeState{found: true, sizeOK: true}},
		{"i3-switcher-centred.json", placeState{found: true, sizeOK: true, centred: true}},
		{"i3-switcher-centred-1px.json", placeState{found: true, sizeOK: true, centred: true}},
		{"i3-switcher-oldsize.json", placeState{found: true, centred: true}},
		{"i3-switcher-none.json", placeState{}},
		{"i3-tree.json", placeState{}},
	} {
		got, err := placeStateFromTree(readFixture(t, c.fixture), "sengu-switcher", 510, 426)
		if err != nil || got != c.want {
			t.Errorf("%s: %+v %v, want %+v", c.fixture, got, err, c.want)
		}
	}
}

// scriptedServer answers GET_TREE with the fixtures in turn (the last one
// again and again) and records the commands.
func scriptedServer(t *testing.T, trees ...string) (string, <-chan string) {
	cmds := make(chan string, 64)
	var mu sync.Mutex
	n := 0
	data := make([][]byte, len(trees))
	for i, f := range trees {
		data[i] = readFixture(t, f)
	}
	sock := fakeSocket(t, func(c net.Conn) {
		typ, payload, err := i3Read(c)
		if err != nil {
			return
		}
		if typ == i3GetTree {
			mu.Lock()
			i := n
			if n < len(data)-1 {
				n++
			}
			mu.Unlock()
			_ = i3Write(c, i3GetTree, data[i])
			return
		}
		cmds <- string(payload)
		_ = i3Write(c, i3RunCommand, []byte(`[{"success":true}]`))
	})
	return sock, cmds
}

func drain(cmds <-chan string) []string {
	var out []string
	for {
		select {
		case c := <-cmds:
			out = append(out, c)
		default:
			return out
		}
	}
}

// Gio's own ConfigureRequest puts the window back after the first command:
// the placer centres it again, then stops after three stable polls.
func TestPlaceWindowRecentresAfterTheWindowsOwnRequest(t *testing.T) {
	sock, cmds := scriptedServer(t, "i3-switcher-centred.json", "i3-switcher-off.json", "i3-switcher-centred.json")
	err := placeWindow(context.Background(), &i3Backend{socket: sock}, "sengu-switcher", 510, 426, time.Millisecond, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`[class="^sengu-switcher$"] resize set 510 px 426 px, move position center`,
		`[class="^sengu-switcher$"] move position center`,
	}
	if got := drain(cmds); !reflect.DeepEqual(got, want) {
		t.Errorf("commands:\n got %q\nwant %q", got, want)
	}
}

func TestPlaceWindowWrongSizeSendsTheWholeCommandAgain(t *testing.T) {
	sock, cmds := scriptedServer(t, "i3-switcher-oldsize.json", "i3-switcher-centred.json")
	if err := placeWindow(context.Background(), &i3Backend{socket: sock}, "sengu-switcher", 510, 426, time.Millisecond, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	got := drain(cmds)
	if len(got) != 2 || got[1] != got[0] {
		t.Errorf("commands %q", got)
	}
}

func TestPlaceWindowGoneEndsQuietly(t *testing.T) {
	sock, _ := scriptedServer(t, "i3-switcher-off.json", "i3-switcher-none.json")
	if err := placeWindow(context.Background(), &i3Backend{socket: sock}, "sengu-switcher", 510, 426, time.Millisecond, 5*time.Second); err != nil {
		t.Errorf("got %v", err)
	}
}

func TestPlaceWindowDeadlineAndCancel(t *testing.T) {
	sock, _ := scriptedServer(t, "i3-switcher-off.json")
	err := placeWindow(context.Background(), &i3Backend{socket: sock}, "sengu-switcher", 510, 426, time.Millisecond, 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "not centred") {
		t.Errorf("deadline: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	if err := placeWindow(ctx, &i3Backend{socket: sock}, "sengu-switcher", 510, 426, time.Millisecond, 5*time.Second); err != nil {
		t.Errorf("cancel: %v", err)
	}
}

// A window i3 never lists (the panel hid before i3 had it) ends the
// placement at the deadline without an error: nothing was there to place.
func TestPlaceWindowNeverSeenIsNotAnError(t *testing.T) {
	sock, _ := scriptedServer(t, "i3-switcher-none.json")
	if err := placeWindow(context.Background(), &i3Backend{socket: sock}, "sengu-switcher", 510, 426, time.Millisecond, 30*time.Millisecond); err != nil {
		t.Errorf("got %v", err)
	}
}

// A placement cancelled by a newer fit while its first command is in
// flight is not an error.
func TestPlaceWindowCancelledFirstCommandIsNotAnError(t *testing.T) {
	answered := make(chan struct{})
	sock := fakeSocket(t, func(c net.Conn) {
		_, _, _ = i3Read(c)
		<-answered // never answers before the cancel
	})
	t.Cleanup(func() { close(answered) })
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	if err := placeWindow(ctx, &i3Backend{socket: sock}, "sengu-switcher", 510, 426, time.Millisecond, 5*time.Second); err != nil {
		t.Errorf("got %v", err)
	}
}

// A size i3 never gives: the whole command goes once more, not on every
// poll, and the deadline still ends it with one error.
func TestPlaceWindowWrongSizeIsAskedOnceMore(t *testing.T) {
	sock, cmds := scriptedServer(t, "i3-switcher-oldsize.json")
	err := placeWindow(context.Background(), &i3Backend{socket: sock}, "sengu-switcher", 510, 426, time.Millisecond, 100*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "not centred") {
		t.Errorf("deadline: %v", err)
	}
	got := drain(cmds)
	if len(got) != 2 || got[0] != got[1] {
		t.Errorf("commands %q, want the whole command twice", got)
	}
}

// A size within placeSlack of the fitted one counts as right.
func TestPlaceStateSizeSlack(t *testing.T) {
	got, err := placeStateFromTree(readFixture(t, "i3-switcher-centred.json"), "sengu-switcher", 510+placeSlack, 426-placeSlack)
	if err != nil || !got.found || !got.sizeOK {
		t.Errorf("%+v %v", got, err)
	}
}
