package switcher

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The fixtures niri-*.json(l) are written by hand from the niri-ipc v26.04
// types (Window, Workspace, Event), not recorded from a live niri (Task 10
// records real ones), so they pin the documented format only. The windows
// and workspaces fixtures are what `niri msg --json` prints, without the
// {"Ok":{...}} envelope the socket adds; the fake server adds it.

// niriServer answers each connection's one request line with reply(req), and
// records the request lines.
func niriServer(t *testing.T, reply func(req string) string) (string, <-chan string) {
	reqs := make(chan string, 8)
	sock := fakeSocket(t, func(c net.Conn) {
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		reqs <- line
		_, _ = c.Write([]byte(reply(line) + "\n"))
	})
	return sock, reqs
}

func fixtureReply(t *testing.T) func(string) string {
	compact := func(name string) string {
		var b bytes.Buffer
		if err := json.Compact(&b, readFixture(t, name)); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	ws, wn := compact("niri-workspaces.json"), compact("niri-windows.json")
	return func(req string) string {
		switch req {
		case `"Workspaces"`:
			return `{"Ok":{"Workspaces":` + ws + `}}`
		case `"Windows"`:
			return `{"Ok":{"Windows":` + wn + `}}`
		}
		return `{"Err":"unexpected ` + strings.ReplaceAll(req, `"`, `'`) + `"}`
	}
}

func TestNiriWindows(t *testing.T) {
	sock, _ := niriServer(t, fixtureReply(t))
	ws, err := NewNiri(sock).Windows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 4 {
		t.Fatalf("got %d windows: %+v", len(ws), ws)
	}
	want := []Window{
		// Unnamed workspace: its index. Rect is the tile's position and size.
		{ID: "12", AppID: "foot", Title: "~/_git/sengu", Workspace: "1", Output: "eDP-1", Focused: true, Rect: image.Rect(0, 30, 960, 1080)},
		// Named workspace: its name. Fractional tile size rounds.
		{ID: "13", AppID: "org.mozilla.firefox", Title: "Sengu - Mozilla Firefox", Workspace: "web", Output: "eDP-1", Rect: image.Rect(640, 30, 1921, 1080)},
		// Index 1 on another output.
		{ID: "14", AppID: "org.pulseaudio.pavucontrol", Title: "Volume Control", Workspace: "1", Output: "HDMI-A-1", Rect: image.Rect(400, 200, 1100, 700)},
		// No workspace, no tile position: no workspace, an empty Rect.
		{ID: "15"},
	}
	for i, w := range want {
		if !reflect.DeepEqual(ws[i], w) {
			t.Errorf("window %d:\n got %+v\nwant %+v", i, ws[i], w)
		}
	}
}

func TestNiriEvents(t *testing.T) {
	data := readFixture(t, "niri-events.jsonl")
	sock := fakeSocket(t, func(c net.Conn) {
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != `"EventStream"` {
			t.Errorf("request: %q %v", line, err)
			return
		}
		_, _ = c.Write([]byte(`{"Ok":"Handled"}` + "\n"))
		_, _ = c.Write(data)
		time.Sleep(time.Second)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch, err := NewNiri(sock).Events(ctx)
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
	// WorkspacesChanged, WindowsChanged, WindowLayoutsChanged and a focus
	// change to nothing are folded into the state or skipped.
	kinds := []EventKind{EvFocus, EvNew, EvTitle, EvClose, EvWorkspace}
	for i, k := range kinds {
		if got[i].Kind != k {
			t.Errorf("event %d: kind %d, want %d", i, got[i].Kind, k)
		}
	}
	if w := got[0].Window; w.ID != "13" || w.AppID != "org.mozilla.firefox" || w.Workspace != "web" || !w.Focused {
		t.Errorf("focus window: %+v", w)
	}
	if w := got[1].Window; w.ID != "16" || w.Title != "vim main.go" || w.Workspace != "web" || w.Output != "eDP-1" {
		t.Errorf("new window: %+v", w)
	}
	if w := got[2].Window; w.ID != "16" || w.Title != "vim util.go" {
		t.Errorf("title window: %+v", w)
	}
	if w := got[3].Window; w.ID != "14" || w.AppID != "org.pulseaudio.pavucontrol" {
		t.Errorf("closed window: %+v", w)
	}
	if w := got[4].Window; w.Workspace != "web" || w.Output != "eDP-1" {
		t.Errorf("workspace event: %+v", w)
	}
	cancel()
	for range ch {
	}
}

func TestNiriFocusAndClose(t *testing.T) {
	sock, reqs := niriServer(t, func(string) string { return `{"Ok":"Handled"}` })
	b := NewNiri(sock)
	ctx := context.Background()
	if err := b.Focus(ctx, Window{ID: "13"}); err != nil {
		t.Fatal(err)
	}
	if got := <-reqs; got != `{"Action":{"FocusWindow":{"id":13}}}` {
		t.Errorf("focus: %s", got)
	}
	if err := b.Close(ctx, "14"); err != nil {
		t.Fatal(err)
	}
	// CloseWindow takes an optional id: Some(14) is the bare number.
	if got := <-reqs; got != `{"Action":{"CloseWindow":{"id":14}}}` {
		t.Errorf("close: %s", got)
	}
}

func TestNiriError(t *testing.T) {
	sock, _ := niriServer(t, func(string) string { return `{"Err":"no such window"}` })
	err := NewNiri(sock).Close(context.Background(), "9")
	if err == nil || !strings.Contains(err.Error(), "no such window") {
		t.Errorf("got %v", err)
	}
	if err := NewNiri(sock).Focus(context.Background(), Window{ID: "x"}); err == nil {
		t.Error("bad id: want error")
	}
}

func TestNiriCaptureClosed(t *testing.T) {
	if _, ok := <-NewNiri("x").Capture(context.Background(), []string{"1"}, 100); ok {
		t.Error("channel should be closed")
	}
}
