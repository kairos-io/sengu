package switcher

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"net"
	"strconv"
)

// niri speaks one JSON value per line on NIRI_SOCKET. A request is a JSON
// line ("Windows", {"Action":{...}}); the reply is one line, externally
// tagged: {"Ok":{"Windows":[...]}} or {"Err":"message"}. After "EventStream"
// and its {"Ok":"Handled"} reply the connection carries one Event per line.
// The types are those of niri-ipc v26.04.

const niriMaxLine = 64 << 20

type niriBackend struct {
	socket string
	grab   ScreenGrab
}

// NewNiri returns a backend for niri that talks to its IPC socket (the value
// of NIRI_SOCKET).
func NewNiri(socket string) Backend { return &niriBackend{socket: socket} }

type niriWorkspace struct {
	ID     uint64  `json:"id"`
	Idx    int     `json:"idx"`
	Name   *string `json:"name"`
	Output *string `json:"output"`
	// IsActive: the workspace its output shows.
	IsActive bool `json:"is_active"`
}

type niriWindow struct {
	ID          uint64  `json:"id"`
	Title       *string `json:"title"`
	AppID       *string `json:"app_id"`
	WorkspaceID *uint64 `json:"workspace_id"`
	IsFocused   bool    `json:"is_focused"`
	Layout      struct {
		TileSize          [2]float64  `json:"tile_size"`
		TilePosInWorkview *[2]float64 `json:"tile_pos_in_workspace_view"`
	} `json:"layout"`
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// niriWorkspaces maps workspace ids to what a Window needs from them.
type niriWorkspaces map[uint64]niriWorkspace

func (m niriWorkspaces) set(list []niriWorkspace) {
	clear(m)
	for _, w := range list {
		m[w.ID] = w
	}
}

// label is the workspace's name if set, else its index.
func (w niriWorkspace) label() string {
	if w.Name != nil && *w.Name != "" {
		return *w.Name
	}
	return strconv.Itoa(w.Idx)
}

func (w niriWindow) window(ws niriWorkspaces) Window {
	out := Window{
		ID:      strconv.FormatUint(w.ID, 10),
		AppID:   deref(w.AppID),
		Title:   deref(w.Title),
		Focused: w.IsFocused,
	}
	if w.WorkspaceID != nil {
		if s, ok := ws[*w.WorkspaceID]; ok {
			out.Workspace = s.label()
			out.Output = deref(s.Output)
		}
	}
	// The tile (window plus its border) is what the user sees as the window.
	// Its position is within the workspace view, which is the output's view
	// for the active workspace; niri gives none for windows off screen.
	if p := w.Layout.TilePosInWorkview; p != nil && w.Layout.TileSize[0] > 0 && w.Layout.TileSize[1] > 0 {
		out.Rect = image.Rect(
			int(math.Round(p[0])), int(math.Round(p[1])),
			int(math.Round(p[0]+w.Layout.TileSize[0])), int(math.Round(p[1]+w.Layout.TileSize[1])))
	}
	return out
}

func (b *niriBackend) dial(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", b.socket)
}

// send writes one request line and returns the reader positioned after the
// reply; the caller owns c. The reply payload is the "Ok" value.
func niriSend(c net.Conn, req string) (*bufio.Reader, json.RawMessage, error) {
	if _, err := c.Write([]byte(req + "\n")); err != nil {
		return nil, nil, err
	}
	r := bufio.NewReaderSize(c, 64<<10)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return nil, nil, err
	}
	var reply struct {
		Ok  json.RawMessage `json:"Ok"`
		Err *string         `json:"Err"`
	}
	if err := json.Unmarshal(line, &reply); err != nil {
		return nil, nil, fmt.Errorf("niri: bad reply: %w", err)
	}
	if reply.Err != nil {
		return nil, nil, fmt.Errorf("niri: %s: %s", req, *reply.Err)
	}
	return r, reply.Ok, nil
}

// request sends one request on a fresh connection and returns the "Ok" value.
func (b *niriBackend) request(ctx context.Context, req string) (json.RawMessage, error) {
	c, err := b.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	_, ok, err := niriSend(c, req)
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return ok, err
}

func (b *niriBackend) workspaces(ctx context.Context) (niriWorkspaces, error) {
	raw, err := b.request(ctx, `"Workspaces"`)
	if err != nil {
		return nil, err
	}
	var r struct {
		Workspaces []niriWorkspace `json:"Workspaces"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("niri: bad workspaces: %w", err)
	}
	m := niriWorkspaces{}
	m.set(r.Workspaces)
	return m, nil
}

func (b *niriBackend) Windows(ctx context.Context) ([]Window, error) {
	ws, err := b.workspaces(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := b.request(ctx, `"Windows"`)
	if err != nil {
		return nil, err
	}
	var r struct {
		Windows []niriWindow `json:"Windows"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("niri: bad windows: %w", err)
	}
	out := make([]Window, 0, len(r.Windows))
	for _, w := range r.Windows {
		out = append(out, w.window(ws))
	}
	return out, nil
}

func (b *niriBackend) action(ctx context.Context, name string, id uint64) error {
	_, err := b.request(ctx, fmt.Sprintf(`{"Action":{%q:{"id":%d}}}`, name, id))
	return err
}

func (b *niriBackend) Focus(ctx context.Context, w Window) error {
	id, err := strconv.ParseUint(w.ID, 10, 64)
	if err != nil {
		return fmt.Errorf("niri: bad window id %q", w.ID)
	}
	return b.action(ctx, "FocusWindow", id)
}

func (b *niriBackend) Close(ctx context.Context, id string) error {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return fmt.Errorf("niri: bad window id %q", id)
	}
	return b.action(ctx, "CloseWindow", n)
}

// Capture pictures the listed windows on the active workspace of their
// output, cropped from that output's pixels at its scale; without a screen
// grab it sends nothing. The windows are read again first: niri reports no
// layout changes, so the positions must be fresh. A window on a hidden
// workspace, or with no position (niri gives none for some), gets none.
func (b *niriBackend) Capture(ctx context.Context, ids []string, maxW int) <-chan Picture {
	ch := make(chan Picture, len(ids))
	if b.grab == nil || len(ids) == 0 {
		close(ch)
		return ch
	}
	go func() {
		defer close(ch)
		shots, places, err := b.shots(ctx, wanted(ids))
		if err != nil {
			return
		}
		captureShots(ctx, b.grab, shots, places, maxW, ch)
	}()
	return ch
}

type niriOutput struct {
	Name    string `json:"name"`
	Logical *struct {
		X      int `json:"x"`
		Y      int `json:"y"`
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"logical"`
}

func (b *niriBackend) shots(ctx context.Context, want map[string]bool) ([]shot, map[string]image.Rectangle, error) {
	raw, err := b.request(ctx, `"Outputs"`)
	if err != nil {
		return nil, nil, err
	}
	var r struct {
		Outputs map[string]niriOutput `json:"Outputs"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, nil, fmt.Errorf("niri: bad outputs: %w", err)
	}
	places := map[string]image.Rectangle{}
	for name, o := range r.Outputs {
		if l := o.Logical; l != nil {
			places[name] = image.Rect(l.X, l.Y, l.X+l.Width, l.Y+l.Height)
		}
	}
	ws, err := b.workspaces(ctx)
	if err != nil {
		return nil, nil, err
	}
	raw, err = b.request(ctx, `"Windows"`)
	if err != nil {
		return nil, nil, err
	}
	var wr struct {
		Windows []niriWindow `json:"Windows"`
	}
	if err := json.Unmarshal(raw, &wr); err != nil {
		return nil, nil, fmt.Errorf("niri: bad windows: %w", err)
	}
	var shots []shot
	for _, nw := range wr.Windows {
		w := nw.window(ws)
		if !want[w.ID] || nw.WorkspaceID == nil || w.Rect.Empty() {
			continue
		}
		if s, ok := ws[*nw.WorkspaceID]; !ok || !s.IsActive {
			continue
		}
		shots = append(shots, shot{id: w.ID, output: w.Output, rect: w.Rect})
	}
	return shots, places, nil
}

func (b *niriBackend) Events(ctx context.Context) (<-chan Event, error) {
	c, err := b.dial(ctx)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	r, _, err := niriSend(c, `"EventStream"`)
	if err != nil {
		stop()
		c.Close()
		return nil, err
	}
	out := make(chan Event, 16)
	go func() {
		defer close(out)
		defer stop()
		defer c.Close()
		st := &niriState{ws: niriWorkspaces{}, wins: map[uint64]niriWindow{}}
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return
			}
			ev, ok := st.event(line)
			if !ok {
				continue
			}
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// niriState is what the event stream needs to remember: events carry
// workspace and window ids, the switcher wants names and titles.
type niriState struct {
	ws   niriWorkspaces
	wins map[uint64]niriWindow
}

// event folds one stream line into the state and returns the switcher Event
// it stands for, if any. Layout, urgency and similar changes give false.
func (s *niriState) event(line []byte) (Event, bool) {
	var e struct {
		WorkspacesChanged *struct {
			Workspaces []niriWorkspace `json:"workspaces"`
		}
		WindowsChanged *struct {
			Windows []niriWindow `json:"windows"`
		}
		WindowOpenedOrChanged *struct {
			Window niriWindow `json:"window"`
		}
		WindowClosed *struct {
			ID uint64 `json:"id"`
		}
		WindowFocusChanged *struct {
			ID *uint64 `json:"id"`
		}
		WorkspaceActivated *struct {
			ID      uint64 `json:"id"`
			Focused bool   `json:"focused"`
		}
	}
	if json.Unmarshal(line, &e) != nil {
		return Event{}, false
	}
	switch {
	case e.WorkspacesChanged != nil:
		s.ws.set(e.WorkspacesChanged.Workspaces)
	case e.WindowsChanged != nil:
		clear(s.wins)
		for _, w := range e.WindowsChanged.Windows {
			s.wins[w.ID] = w
		}
	case e.WindowOpenedOrChanged != nil:
		w := e.WindowOpenedOrChanged.Window
		old, known := s.wins[w.ID]
		s.wins[w.ID] = w
		win := w.window(s.ws)
		switch {
		case !known:
			return Event{Kind: EvNew, Window: win}, true
		case deref(old.Title) != deref(w.Title):
			return Event{Kind: EvTitle, Window: win}, true
		case old.window(s.ws).Workspace != win.Workspace:
			return Event{Kind: EvWorkspace, Window: win}, true
		}
	case e.WindowClosed != nil:
		w, known := s.wins[e.WindowClosed.ID]
		delete(s.wins, e.WindowClosed.ID)
		if !known {
			w.ID = e.WindowClosed.ID
		}
		return Event{Kind: EvClose, Window: w.window(s.ws)}, true
	case e.WindowFocusChanged != nil:
		if e.WindowFocusChanged.ID == nil {
			return Event{}, false
		}
		w, ok := s.wins[*e.WindowFocusChanged.ID]
		if !ok {
			return Event{}, false
		}
		w.IsFocused = true
		s.wins[w.ID] = w
		return Event{Kind: EvFocus, Window: w.window(s.ws)}, true
	case e.WorkspaceActivated != nil:
		if !e.WorkspaceActivated.Focused {
			return Event{}, false
		}
		w, ok := s.ws[e.WorkspaceActivated.ID]
		if !ok {
			return Event{}, false
		}
		return Event{Kind: EvWorkspace, Window: Window{Workspace: w.label(), Output: deref(w.Output)}}, true
	}
	return Event{}, false
}
