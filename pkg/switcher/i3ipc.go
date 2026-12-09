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

type i3Backend struct{ socket string }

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

// Capture sends no pictures yet: the channel is closed at once.
func (b *i3Backend) Capture(ctx context.Context, ids []string, maxW int) <-chan Picture {
	ch := make(chan Picture)
	close(ch)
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
	ID               int64  `json:"id"`
	Type             string `json:"type"`
	Name             string `json:"name"`
	OutputName       string `json:"output"`
	Layout           string `json:"layout"`
	AppID            string `json:"app_id"`
	PID              int    `json:"pid"`
	Window           *int64 `json:"window"`
	Focused          bool   `json:"focused"`
	Rect             i3Rect `json:"rect"`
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
