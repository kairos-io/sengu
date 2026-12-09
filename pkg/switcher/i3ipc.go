package switcher

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// i3 IPC message types (sway speaks the same protocol).
const (
	i3RunCommand = 0
	i3Subscribe  = 2
	i3GetTree    = 4

	i3EvWorkspace = 0x80000000
	i3EvWindow    = 0x80000003

	i3Magic      = "i3-ipc"
	i3MaxPayload = 64 << 20
)

const i3Scratch = "__i3_scratch"

type i3Backend struct {
	socket string
	grab   ScreenGrab
}

// NewI3IPC returns a backend for sway or i3 that talks to the IPC socket
// (the value of SWAYSOCK or I3SOCK).
func NewI3IPC(socket string) Backend { return &i3Backend{socket: socket} }

func i3Write(w io.Writer, typ uint32, payload []byte) error {
	buf := make([]byte, 0, 14+len(payload))
	buf = append(buf, i3Magic...)
	buf = binary.NativeEndian.AppendUint32(buf, uint32(len(payload)))
	buf = binary.NativeEndian.AppendUint32(buf, typ)
	buf = append(buf, payload...)
	_, err := w.Write(buf)
	return err
}

func i3Read(r io.Reader) (uint32, []byte, error) {
	var hdr [14]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	if string(hdr[:6]) != i3Magic {
		return 0, nil, errors.New("i3ipc: bad magic")
	}
	n := binary.NativeEndian.Uint32(hdr[6:10])
	if n > i3MaxPayload {
		return 0, nil, fmt.Errorf("i3ipc: payload of %d bytes is too large", n)
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return binary.NativeEndian.Uint32(hdr[10:14]), payload, nil
}

func (b *i3Backend) dial(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", b.socket)
}

// request sends one message on a fresh connection and returns the reply.
func (b *i3Backend) request(ctx context.Context, typ uint32, payload string) ([]byte, error) {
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
	if err := i3Write(c, typ, []byte(payload)); err != nil {
		return nil, err
	}
	_, reply, err := i3Read(c)
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return reply, err
}

func (b *i3Backend) command(ctx context.Context, cmd string) error {
	reply, err := b.request(ctx, i3RunCommand, cmd)
	if err != nil {
		return err
	}
	var res []struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(reply, &res); err != nil {
		return fmt.Errorf("i3ipc: bad command reply: %w", err)
	}
	for _, r := range res {
		if !r.Success {
			return fmt.Errorf("i3ipc: %q failed: %s", cmd, r.Error)
		}
	}
	return nil
}

func (b *i3Backend) Windows(ctx context.Context) ([]Window, error) {
	reply, err := b.request(ctx, i3GetTree, "")
	if err != nil {
		return nil, err
	}
	return windowsFromTree(reply)
}

func (b *i3Backend) Focus(ctx context.Context, w Window) error {
	if w.Scratchpad {
		return b.command(ctx, fmt.Sprintf("[con_id=%s] scratchpad show", w.ID))
	}
	return b.command(ctx, fmt.Sprintf("[con_id=%s] focus", w.ID))
}

func (b *i3Backend) Close(ctx context.Context, id string) error {
	return b.command(ctx, fmt.Sprintf("[con_id=%s] kill", id))
}

// Capture pictures the listed windows that are on screen now, cropped from
// their output's pixels; without a screen grab it sends nothing. The tree
// is read again first, so the rectangles are the current ones.
func (b *i3Backend) Capture(ctx context.Context, ids []string, maxW int) <-chan Picture {
	ch := make(chan Picture, len(ids))
	if b.grab == nil || len(ids) == 0 {
		close(ch)
		return ch
	}
	go func() {
		defer close(ch)
		reply, err := b.request(ctx, i3GetTree, "")
		if err != nil {
			return
		}
		shots, places, err := shotsFromTree(reply, wanted(ids))
		if err != nil {
			return
		}
		captureShots(ctx, b.grab, shots, places, maxW, ch)
	}()
	return ch
}

func (b *i3Backend) Events(ctx context.Context) (<-chan Event, error) {
	c, err := b.dial(ctx)
	if err != nil {
		return nil, err
	}
	if err := i3Write(c, i3Subscribe, []byte(`["window","workspace"]`)); err != nil {
		c.Close()
		return nil, err
	}
	_, reply, err := i3Read(c)
	if err != nil {
		c.Close()
		return nil, err
	}
	var ok struct {
		Success bool `json:"success"`
	}
	if json.Unmarshal(reply, &ok) != nil || !ok.Success {
		c.Close()
		return nil, fmt.Errorf("i3ipc: subscribe refused: %s", reply)
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	out := make(chan Event, 16)
	go func() {
		defer close(out)
		defer stop()
		defer c.Close()
		for {
			typ, payload, err := i3Read(c)
			if err != nil {
				return
			}
			ev, ok := eventFromMessage(typ, payload)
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

// i3Node is one node of the GET_TREE reply, for both sway and i3.
type i3Node struct {
	ID               int64   `json:"id"`
	Type             string  `json:"type"`
	Name             string  `json:"name"`
	OutputName       string  `json:"output"`
	Layout           string  `json:"layout"`
	AppID            string  `json:"app_id"`
	PID              int     `json:"pid"`
	Window           *int64  `json:"window"`
	Focused          bool    `json:"focused"`
	FullscreenMode   int     `json:"fullscreen_mode"`
	Visible          *bool   `json:"visible"`
	Focus            []int64 `json:"focus"`
	Rect             i3Rect  `json:"rect"`
	WindowProperties *struct {
		Class    string `json:"class"`
		Instance string `json:"instance"`
	} `json:"window_properties"`
	Nodes         []*i3Node `json:"nodes"`
	FloatingNodes []*i3Node `json:"floating_nodes"`
}

type i3Rect struct{ X, Y, Width, Height int }

func (n *i3Node) isWindow() bool {
	if (n.Type != "con" && n.Type != "floating_con") || len(n.Nodes) > 0 || len(n.FloatingNodes) > 0 {
		return false
	}
	return n.AppID != "" || n.WindowProperties != nil || n.Window != nil || n.PID > 0
}

// appID is what the launcher matches against desktop entries: the Wayland
// app_id, or for an X11 window the WM_CLASS class (desktop entries name it
// in StartupWMClass, and it is the class, not the instance, that they use),
// with the instance only as a fallback.
func (n *i3Node) appID() string {
	if n.AppID != "" {
		return n.AppID
	}
	if p := n.WindowProperties; p != nil {
		if p.Class != "" {
			return p.Class
		}
		return p.Instance
	}
	return ""
}

func (n *i3Node) window(output string, origin image.Point, ws string) Window {
	r := n.Rect
	return Window{
		ID:         strconv.FormatInt(n.ID, 10),
		AppID:      n.appID(),
		Title:      n.Name,
		Workspace:  ws,
		Output:     output,
		Focused:    n.Focused,
		Scratchpad: ws == i3Scratch,
		Rect: image.Rect(r.X, r.Y, r.X+r.Width, r.Y+r.Height).
			Sub(origin),
	}
}

func windowsFromTree(data []byte) ([]Window, error) {
	var root i3Node
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("i3ipc: bad tree: %w", err)
	}
	var out []Window
	var walk func(n *i3Node, output string, origin image.Point, ws string)
	walk = func(n *i3Node, output string, origin image.Point, ws string) {
		switch n.Type {
		case "output":
			output = n.Name
			origin = image.Pt(n.Rect.X, n.Rect.Y)
			if output == "__i3" { // the scratchpad's pseudo output
				origin = image.Point{}
			}
		case "workspace":
			ws = n.Name
		}
		if n.Layout == "dockarea" { // i3bar, polybar and other docks are not switchable
			return
		}
		if n.isWindow() {
			out = append(out, n.window(output, origin, ws))
			return
		}
		for _, c := range n.Nodes {
			walk(c, output, origin, ws)
		}
		for _, c := range n.FloatingNodes {
			walk(c, output, origin, ws)
		}
	}
	walk(&root, "", image.Point{}, "")
	return out, nil
}

// shotsFromTree lists the wanted windows that are on screen, with their
// rectangles relative to their output, and the outputs' places.
// sway says itself which views are visible; for i3 a window is on screen
// when its workspace is the one its output shows (the first in the
// output's, or its content container's, focus order), it is the front tab
// of every tabbed or stacked container above it, and no other window of
// its workspace is fullscreen. A window under a floating one still counts.
func shotsFromTree(data []byte, want map[string]bool) ([]shot, map[string]image.Rectangle, error) {
	var root i3Node
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, nil, fmt.Errorf("i3ipc: bad tree: %w", err)
	}
	var shots []shot
	places := map[string]image.Rectangle{}
	front := func(parent, child *i3Node, i int) bool {
		if len(parent.Focus) > 0 {
			return parent.Focus[0] == child.ID
		}
		return i == 0
	}
	var walk func(n *i3Node, shown bool, output string, origin image.Point)
	walk = func(n *i3Node, shown bool, output string, origin image.Point) {
		switch n.Type {
		case "output":
			if n.Name == "__i3" {
				return
			}
			output = n.Name
			origin = image.Pt(n.Rect.X, n.Rect.Y)
			places[output] = image.Rect(n.Rect.X, n.Rect.Y, n.Rect.X+n.Rect.Width, n.Rect.Y+n.Rect.Height)
		case "workspace":
			if fs := fullscreenIn(n); fs != nil && shown {
				walk(fs, true, output, origin)
				return
			}
		}
		if n.Layout == "dockarea" {
			return
		}
		if n.isWindow() {
			id := strconv.FormatInt(n.ID, 10)
			on := shown
			if n.Visible != nil {
				on = *n.Visible
			}
			if on && want[id] && output != "" {
				w := n.window(output, origin, "")
				shots = append(shots, shot{id: id, output: output, rect: w.Rect})
			}
			return
		}
		for i, c := range n.Nodes {
			on := shown
			if c.Type == "workspace" || n.Layout == "tabbed" || n.Layout == "stacked" {
				on = on && front(n, c, i)
			}
			walk(c, on, output, origin)
		}
		for _, c := range n.FloatingNodes {
			walk(c, shown, output, origin)
		}
	}
	walk(&root, true, "", image.Point{})
	return shots, places, nil
}

// fullscreenIn is the workspace's fullscreen container, if any.
func fullscreenIn(n *i3Node) *i3Node {
	for _, list := range [][]*i3Node{n.Nodes, n.FloatingNodes} {
		for _, c := range list {
			if c.FullscreenMode == 1 {
				return c
			}
			if fs := fullscreenIn(c); fs != nil {
				return fs
			}
		}
	}
	return nil
}

// eventFromMessage maps an IPC event to a switcher Event. Changes the
// switcher does not care about (fullscreen, urgent, mark, floating) give false.
func eventFromMessage(typ uint32, payload []byte) (Event, bool) {
	switch typ {
	case i3EvWindow:
		var e struct {
			Change    string  `json:"change"`
			Container *i3Node `json:"container"`
		}
		if json.Unmarshal(payload, &e) != nil || e.Container == nil {
			return Event{}, false
		}
		var kind EventKind
		switch e.Change {
		case "new":
			kind = EvNew
		case "close":
			kind = EvClose
		case "focus":
			kind = EvFocus
		case "title":
			kind = EvTitle
		case "move":
			kind = EvWorkspace
		default:
			return Event{}, false
		}
		return Event{Kind: kind, Window: e.Container.window("", image.Point{}, "")}, true
	case i3EvWorkspace:
		var e struct {
			Change  string  `json:"change"`
			Current *i3Node `json:"current"`
		}
		if json.Unmarshal(payload, &e) != nil || e.Current == nil || e.Change != "focus" {
			return Event{}, false
		}
		return Event{Kind: EvWorkspace, Window: Window{Workspace: e.Current.Name, Output: e.Current.OutputName}}, true
	}
	return Event{}, false
}

// placeCommand is the i3 command list that sizes the windows of an X11
// class (width and height in pixels) and then centres them on the output
// they are on. The class is matched whole (anchored, regexp metacharacters
// and quotes escaped).
func placeCommand(class string, w, h int) string {
	return fmt.Sprintf("%sresize set %d px %d px, move position center", classCriteria(class), w, h)
}

// centerCommand centres the windows of the class, keeping their size.
func centerCommand(class string) string {
	return classCriteria(class) + "move position center"
}

// classCriteria is the i3 criteria that match an X11 class whole.
func classCriteria(class string) string {
	var b strings.Builder
	for _, r := range class {
		if strings.ContainsRune(`\.+*?()|[]{}^$"`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return `[class="^` + b.String() + `$"] `
}

// PlaceWindow asks i3 at socket to give the floating windows of the X11
// class the size w x h pixels and centre them on their output. i3 centres
// a floating window once, when it maps, and keeps its top-left corner on
// a resize after, so a window that changes size while it shows needs this.
// It is one command list: i3 runs it in order on the same container, so
// the centring uses the new size. For a floating window `resize set` sets
// the container's rectangle (i3's floating_resize), which is the window's
// when the border is 0 pixels and there is no title bar, as for this one.
//
// The window's own ConfigureRequest (Gio asks for its size and position
// from its own X connection) can reach i3 after that command and put the
// window back at its old top-left corner, so PlaceWindow then watches the
// tree and sends `move position center` again until the window has stood
// centred at that size for placeStable polls in a row, or placeDeadline
// passes (it returns an error then). A wrong size is asked for again once,
// not on every poll. It returns nil at once if the window is gone (the
// panel hid), and at the deadline if i3 never listed it (the panel hid
// before i3 had it), or when ctx is cancelled (a newer placement).
func PlaceWindow(ctx context.Context, socket, class string, w, h int) error {
	return placeWindow(ctx, &i3Backend{socket: socket}, class, w, h, placeInterval, placeDeadline)
}

const (
	placeInterval = 25 * time.Millisecond
	placeDeadline = time.Second
	placeStable   = 3
	placeSlack    = 2 // px: i3 rounds the centre and the size in whole pixels
)

func placeWindow(ctx context.Context, b *i3Backend, class string, w, h int, every, deadline time.Duration) error {
	if err := b.command(ctx, placeCommand(class, w, h)); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			return nil // a newer placement took over before i3 answered
		}
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	tick := time.NewTicker(every)
	defer tick.Stop()
	var seen bool
	stable := 0
	// resent: the whole command was sent again for a wrong size. Once
	// is enough: a size i3 does not give after two tries it will not
	// give, and resending it every poll only fills i3's log.
	resent := false
	for {
		select {
		case <-ctx.Done():
			switch {
			case !errors.Is(ctx.Err(), context.DeadlineExceeded):
				return nil // a newer placement took over
			case !seen:
				// i3 never listed the window: it hid before i3 had
				// its container. Nothing to place.
				return nil
			case stable < placeStable:
				return fmt.Errorf("i3ipc: the %s window was not centred at %dx%d in %v", class, w, h, deadline)
			}
			return nil
		case <-tick.C:
		}
		reply, err := b.request(ctx, i3GetTree, "")
		if err != nil {
			continue
		}
		st, err := placeStateFromTree(reply, class, w, h)
		if err != nil {
			continue
		}
		switch {
		case !st.found && seen:
			return nil // gone: the panel hid
		case !st.found:
			continue
		}
		seen = true
		switch {
		case st.sizeOK && st.centred:
			if stable++; stable >= placeStable {
				return nil
			}
		case st.sizeOK:
			stable = 0
			_ = b.command(ctx, centerCommand(class))
		case !resent:
			stable = 0
			resent = true
			_ = b.command(ctx, placeCommand(class, w, h))
		default:
			// The size stays wrong: keep it centred at least.
			stable = 0
			if !st.centred {
				_ = b.command(ctx, centerCommand(class))
			}
		}
	}
}

// placeState is where a window of an X11 class stands in a GET_TREE reply.
type placeState struct {
	found   bool // a floating window of the class exists
	sizeOK  bool // its size is w x h, within placeSlack
	centred bool // its centre is its workspace's centre, within placeSlack
}

// placeStateFromTree finds the floating container of the class (the
// container holding a window of that class, or its own window properties)
// and compares its rectangle with w x h and with the centre of its
// workspace's rectangle, which is what `move position center` centres on
// (i3's cmd_move_window_to_center: con_get_workspace(con)->rect).
func placeStateFromTree(data []byte, class string, w, h int) (placeState, error) {
	var root i3Node
	if err := json.Unmarshal(data, &root); err != nil {
		return placeState{}, fmt.Errorf("i3ipc: bad tree: %w", err)
	}
	var has func(n *i3Node) bool
	has = func(n *i3Node) bool {
		if p := n.WindowProperties; p != nil && p.Class == class {
			return true
		}
		for _, c := range n.Nodes {
			if has(c) {
				return true
			}
		}
		return false
	}
	var st placeState
	var walk func(n *i3Node, ws *i3Node)
	walk = func(n *i3Node, ws *i3Node) {
		if n.Type == "workspace" {
			ws = n
		}
		for _, f := range n.FloatingNodes {
			if !st.found && ws != nil && has(f) {
				st.found = true
				r, wr := f.Rect, ws.Rect
				st.sizeOK = abs(r.Width-w) <= placeSlack && abs(r.Height-h) <= placeSlack
				dx := r.X + r.Width/2 - (wr.X + wr.Width/2)
				dy := r.Y + r.Height/2 - (wr.Y + wr.Height/2)
				st.centred = abs(dx) <= placeSlack && abs(dy) <= placeSlack
			}
		}
		for _, c := range n.Nodes {
			walk(c, ws)
		}
		for _, c := range n.FloatingNodes {
			walk(c, ws)
		}
	}
	walk(&root, nil)
	return st, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
