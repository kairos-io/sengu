package switcher

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// fakeCompositor is a Wayland server that speaks only what the screencopy
// client needs: the registry, wl_output (with its name), wl_shm pools and
// buffers, and zwlr_screencopy_manager_v1 capture_output. A copied frame
// is painted by the output's paint function, in XRGB8888.
type fakeCompositor struct {
	t       *testing.T
	sock    string
	outputs []fakeOutput
	// fail makes every frame fail.
	fail bool
	// yInvert sends frames upside down with the y_invert flag.
	yInvert bool

	mu sync.Mutex
	// pools are what /proc says each received pool fd is.
	pools []string
}

type fakeOutput struct {
	name  string
	w, h  int
	paint func(x, y int) color.RGBA
}

const (
	fakeGlobalShm = 1
	fakeGlobalSC  = 2
	fakeGlobalOut = 10 // + index
)

func newFakeCompositor(t *testing.T, outputs ...fakeOutput) *fakeCompositor {
	fc := &fakeCompositor{t: t, outputs: outputs}
	dir := t.TempDir()
	fc.sock = filepath.Join(dir, "wayland-test")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: fc.sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.AcceptUnix()
			if err != nil {
				return
			}
			go fc.serve(c)
		}
	}()
	return fc
}

func (fc *fakeCompositor) poolPaths() []string {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return append([]string(nil), fc.pools...)
}

type fakePool struct {
	fd   int
	size int
}

type fakeBuffer struct {
	pool              *fakePool
	off, w, h, stride int
	format            uint32
}

type fakeFrame struct {
	out *fakeOutput
}

func (fc *fakeCompositor) serve(c *net.UnixConn) {
	w := &wlWire{c: c}
	defer w.close()
	kinds := map[uint32]string{1: "wl_display"}
	pools := map[uint32]*fakePool{}
	buffers := map[uint32]*fakeBuffer{}
	frames := map[uint32]*fakeFrame{}
	outs := map[uint32]*fakeOutput{}
	defer func() {
		for _, p := range pools {
			unix.Close(p.fd)
		}
	}()
	for {
		m, err := w.read()
		if err != nil {
			return
		}
		a := &m.arg
		switch kinds[m.obj] + fmt.Sprint(".", m.op) {
		case "wl_display.0": // sync
			cb := a.u()
			_ = w.send(cb, 0, newArgs().u(1))
			_ = w.send(1, 1, newArgs().u(cb)) // delete_id
		case "wl_display.1": // get_registry
			reg := a.u()
			kinds[reg] = "wl_registry"
			_ = w.send(reg, 0, newArgs().u(fakeGlobalShm).s("wl_shm").u(1))
			_ = w.send(reg, 0, newArgs().u(fakeGlobalSC).s("zwlr_screencopy_manager_v1").u(3))
			for i := range fc.outputs {
				_ = w.send(reg, 0, newArgs().u(uint32(fakeGlobalOut+i)).s("wl_output").u(4))
			}
		case "wl_registry.0": // bind
			name, iface, ver, id := a.u(), a.s(), a.u(), a.u()
			kinds[id] = iface
			if iface == "wl_output" {
				o := &fc.outputs[int(name)-fakeGlobalOut]
				outs[id] = o
				if ver >= 4 {
					_ = w.send(id, 4, newArgs().s(o.name))
				}
				_ = w.send(id, 2, newArgs()) // done
			}
		case "wl_shm.0": // create_pool
			id := a.u()
			size := int(a.i())
			fd := w.fd()
			if fd < 0 {
				fc.t.Error("create_pool without an fd")
				return
			}
			link, _ := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
			fc.mu.Lock()
			fc.pools = append(fc.pools, link)
			fc.mu.Unlock()
			kinds[id] = "wl_shm_pool"
			pools[id] = &fakePool{fd: fd, size: size}
		case "wl_shm_pool.0": // create_buffer
			id, off, bw, bh, stride, format := a.u(), a.i(), a.i(), a.i(), a.i(), a.u()
			kinds[id] = "wl_buffer"
			buffers[id] = &fakeBuffer{pool: pools[m.obj], off: int(off), w: int(bw), h: int(bh), stride: int(stride), format: format}
		case "zwlr_screencopy_manager_v1.0": // capture_output
			id, _, out := a.u(), a.i(), a.u()
			kinds[id] = "zwlr_screencopy_frame_v1"
			o := outs[out]
			frames[id] = &fakeFrame{out: o}
			fc.mu.Lock()
			fail := fc.fail
			fc.mu.Unlock()
			if fail || o == nil {
				_ = w.send(id, 3, newArgs()) // failed
				continue
			}
			_ = w.send(id, 0, newArgs().u(wlShmXRGB8888).u(uint32(o.w)).u(uint32(o.h)).u(uint32(o.w*4)))
			_ = w.send(id, 5, newArgs().u(0x34325258).u(uint32(o.w)).u(uint32(o.h))) // a dmabuf offer, ignored
			_ = w.send(id, 6, newArgs())                                             // buffer_done
		case "zwlr_screencopy_frame_v1.0": // copy
			b := buffers[a.u()]
			f := frames[m.obj]
			if b == nil || f == nil || b.w != f.out.w || b.h != f.out.h || b.format != wlShmXRGB8888 {
				fc.t.Errorf("bad copy: buffer %+v", b)
				_ = w.send(m.obj, 3, newArgs())
				continue
			}
			fc.paint(b, f.out)
			var flags uint32
			fc.mu.Lock()
			inv := fc.yInvert
			fc.mu.Unlock()
			if inv {
				flags = 1
			}
			_ = w.send(m.obj, 1, newArgs().u(flags))
			_ = w.send(m.obj, 2, newArgs().u(0).u(1).u(0)) // ready
		}
		if a.err != nil {
			fc.t.Errorf("bad request on %s: %v", kinds[m.obj], a.err)
			return
		}
	}
}

func (fc *fakeCompositor) paint(b *fakeBuffer, o *fakeOutput) {
	mem, err := unix.Mmap(b.pool.fd, 0, b.pool.size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		fc.t.Errorf("mmap: %v", err)
		return
	}
	defer unix.Munmap(mem)
	fc.mu.Lock()
	inv := fc.yInvert
	fc.mu.Unlock()
	for y := 0; y < o.h; y++ {
		sy := y
		if inv {
			sy = o.h - 1 - y
		}
		row := mem[b.off+y*b.stride:]
		for x := 0; x < o.w; x++ {
			c := o.paint(x, sy)
			row[4*x], row[4*x+1], row[4*x+2], row[4*x+3] = c.B, c.G, c.R, 0x00
		}
	}
}

var (
	red   = color.RGBA{255, 0, 0, 255}
	blue  = color.RGBA{0, 0, 255, 255}
	green = color.RGBA{0, 255, 0, 255}
	white = color.RGBA{255, 255, 255, 255}
	cyan  = color.RGBA{0, 255, 255, 255}
)

// quadrants paints r (in buffer pixels) in four colours and the rest red.
func quadrants(r image.Rectangle) func(x, y int) color.RGBA {
	mid := r.Min.Add(r.Size().Div(2))
	return func(x, y int) color.RGBA {
		if !image.Pt(x, y).In(r) {
			return red
		}
		switch {
		case x < mid.X && y < mid.Y:
			return blue
		case y < mid.Y:
			return green
		case x < mid.X:
			return white
		}
		return cyan
	}
}

func near(a, b color.Color) bool {
	r1, g1, b1, _ := a.RGBA()
	r2, g2, b2, _ := b.RGBA()
	d := func(x, y uint32) bool { return x>>8 <= y>>8+8 && y>>8 <= x>>8+8 }
	return d(r1, r2) && d(g1, g2) && d(b1, b2)
}

// checkQuadrants checks that img shows exactly the painted region: the four
// colours in its corners and no red anywhere.
func checkQuadrants(t *testing.T, img image.Image) {
	t.Helper()
	b := img.Bounds()
	for _, c := range []struct {
		p    image.Point
		want color.RGBA
	}{
		{b.Min, blue},
		{image.Pt(b.Max.X-1, b.Min.Y), green},
		{image.Pt(b.Min.X, b.Max.Y-1), white},
		{b.Max.Sub(image.Pt(1, 1)), cyan},
	} {
		if got := img.At(c.p.X, c.p.Y); !near(got, c.want) {
			t.Errorf("pixel %v is %v, want %v", c.p, got, c.want)
		}
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if r>>8 > 100 && g>>8 < 100 && bl>>8 < 100 {
				t.Fatalf("pixel (%d,%d) is red: outside the window", x, y)
			}
		}
	}
}

// swayTree is a GET_TREE reply: one output at (ox,0) of logical size
// lw×lh, workspace 1 shown, one window per rect (IDs 100, 101, ...).
func swayTree(output string, ox, lw, lh int, wins ...image.Rectangle) []byte {
	var nodes []map[string]any
	var focus []int
	for i, r := range wins {
		id := 100 + i
		focus = append(focus, id)
		nodes = append(nodes, map[string]any{
			"id": id, "type": "con", "name": fmt.Sprint("w", i), "app_id": "foot", "pid": 10 + i,
			"visible": true, "focus": []int{}, "nodes": []any{}, "floating_nodes": []any{},
			"rect": map[string]int{"x": r.Min.X, "y": r.Min.Y, "width": r.Dx(), "height": r.Dy()},
		})
	}
	tree := map[string]any{
		"id": 1, "type": "root", "name": "root", "rect": map[string]int{"x": 0, "y": 0, "width": ox + lw, "height": lh},
		"focus": []int{2},
		"nodes": []any{map[string]any{
			"id": 2, "type": "output", "name": output, "focus": []int{3},
			"rect": map[string]int{"x": ox, "y": 0, "width": lw, "height": lh},
			"nodes": []any{map[string]any{
				"id": 3, "type": "workspace", "name": "1", "layout": "splith", "focus": focus,
				"rect":  map[string]int{"x": ox, "y": 0, "width": lw, "height": lh},
				"nodes": nodes, "floating_nodes": []any{},
			}},
		}},
	}
	b, _ := json.Marshal(tree)
	return b
}

// treeServer answers every GET_TREE with tree.
func treeServer(t *testing.T, tree []byte) string {
	return fakeSocket(t, func(c net.Conn) {
		for {
			typ, _, err := i3Read(c)
			if err != nil {
				return
			}
			if typ != i3GetTree {
				t.Errorf("unexpected message %d", typ)
				return
			}
			_ = i3Write(c, typ, tree)
		}
	})
}

func collect(t *testing.T, ch <-chan Picture) map[string]Picture {
	t.Helper()
	out := map[string]Picture{}
	timeout := time.After(10 * time.Second)
	for {
		select {
		case p, ok := <-ch:
			if !ok {
				return out
			}
			out[p.WindowID] = p
		case <-timeout:
			t.Fatal("capture did not finish")
		}
	}
}

// A 3840×2160 output at scale 2 (logical 1920×1080, placed right of
// another output): the window at logical (200,100) 640×360 is the buffer's
// (400,200) 1280×720, and its picture is 416 pixels wide and shows exactly
// that region.
func TestCropAndScale(t *testing.T) {
	region := image.Rect(400, 200, 1680, 920)
	fc := newFakeCompositor(t, fakeOutput{name: "DP-2", w: 3840, h: 2160, paint: quadrants(region)})
	win := image.Rect(1920+200, 100, 1920+840, 460) // global layout coordinates
	sock := treeServer(t, swayTree("DP-2", 1920, 1920, 1080, win))
	be := WithScreenGrab(NewI3IPC(sock), WaylandScreencopy(fc.sock))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	before := time.Now()
	pics := collect(t, be.Capture(ctx, []string{"100"}, 416))
	p, ok := pics["100"]
	if !ok || len(pics) != 1 {
		t.Fatalf("pictures %v, want one of window 100", pics)
	}
	if got := p.Img.Bounds().Size(); got != image.Pt(416, 234) {
		t.Fatalf("picture is %v, want 416×234", got)
	}
	if p.At.Before(before) {
		t.Errorf("picture time %v is before the capture", p.At)
	}
	checkQuadrants(t, p.Img)
}

// An upside-down frame (y_invert) is turned the right way up.
func TestCropAndScaleYInvert(t *testing.T) {
	region := image.Rect(100, 50, 300, 150)
	fc := newFakeCompositor(t, fakeOutput{name: "eDP-1", w: 800, h: 600, paint: quadrants(region)})
	fc.mu.Lock()
	fc.yInvert = true
	fc.mu.Unlock()
	sock := treeServer(t, swayTree("eDP-1", 0, 800, 600, region))
	be := WithScreenGrab(NewI3IPC(sock), WaylandScreencopy(fc.sock))
	pics := collect(t, be.Capture(context.Background(), []string{"100"}, 416))
	p, ok := pics["100"]
	if !ok {
		t.Fatal("no picture")
	}
	if got := p.Img.Bounds().Size(); got != image.Pt(200, 100) {
		t.Fatalf("picture is %v, want 200×100 (never scaled up)", got)
	}
	checkQuadrants(t, p.Img)
}

// A failed frame gives no picture and ends the capture.
func TestScreencopyFailed(t *testing.T) {
	fc := newFakeCompositor(t, fakeOutput{name: "eDP-1", w: 800, h: 600, paint: quadrants(image.Rect(0, 0, 10, 10))})
	fc.mu.Lock()
	fc.fail = true
	fc.mu.Unlock()
	sock := treeServer(t, swayTree("eDP-1", 0, 800, 600, image.Rect(0, 0, 10, 10)))
	be := WithScreenGrab(NewI3IPC(sock), WaylandScreencopy(fc.sock))
	if pics := collect(t, be.Capture(context.Background(), []string{"100"}, 416)); len(pics) != 0 {
		t.Fatalf("pictures from a failed frame: %v", pics)
	}
}

// The capture writes nothing to disk: HOME, the XDG directories and TMPDIR
// stay empty, and the shared buffer the compositor gets is a memfd.
func TestNothingWrittenToDisk(t *testing.T) {
	region := image.Rect(400, 200, 1680, 920)
	fc := newFakeCompositor(t, fakeOutput{name: "DP-1", w: 3840, h: 2160, paint: quadrants(region)})
	sock := treeServer(t, swayTree("DP-1", 0, 1920, 1080, image.Rect(200, 100, 840, 460)))
	root := t.TempDir()
	for _, v := range []string{"HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "TMPDIR"} {
		dir := filepath.Join(root, strings.ToLower(v))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(v, dir)
	}
	be := WithScreenGrab(NewI3IPC(sock), WaylandScreencopy(fc.sock))
	if pics := collect(t, be.Capture(context.Background(), []string{"100"}, 416)); len(pics) != 1 {
		t.Fatalf("%d pictures, want 1", len(pics))
	}
	var files []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	if len(files) != 0 {
		t.Fatalf("files written: %v", files)
	}
	pools := fc.poolPaths()
	if len(pools) == 0 {
		t.Fatal("no pool was shared")
	}
	for _, p := range pools {
		if !strings.HasPrefix(p, "/memfd:") {
			t.Errorf("the pool is %q, not a memfd", p)
		}
	}
}

// Only windows on screen now are captured: not the scratchpad, not a
// hidden workspace's, not a tab behind another, not a window under a
// fullscreen one. Their rects are cropped per output.
func TestI3CaptureVisibleOnly(t *testing.T) {
	cases := []struct {
		name string
		tree []byte
		want []string
		size image.Point // every output's logical size
	}{
		{"sway fixture", readFixture(t, "sway-tree.json"), []string{"20", "22", "23", "24"}, image.Pt(1920, 1080)},
		{"i3 fixture", readFixture(t, "i3-tree.json"), []string{"94000000000021", "94000000000022"}, image.Pt(1920, 1080)},
		{"tabs", []byte(`{"id":1,"type":"root","rect":{"x":0,"y":0,"width":800,"height":600},"nodes":[
			{"id":2,"type":"output","name":"eDP-1","rect":{"x":0,"y":0,"width":800,"height":600},"nodes":[
			 {"id":3,"type":"con","name":"content","focus":[4],"nodes":[
			  {"id":4,"type":"workspace","name":"1","focus":[5],"nodes":[
			   {"id":5,"type":"con","layout":"tabbed","focus":[7,6],"rect":{"x":0,"y":0,"width":800,"height":600},"nodes":[
			    {"id":6,"type":"con","window":61,"rect":{"x":0,"y":20,"width":800,"height":580},"window_properties":{"class":"A"}},
			    {"id":7,"type":"con","window":71,"rect":{"x":0,"y":20,"width":800,"height":580},"window_properties":{"class":"B"}}]}]}]}]}]}`),
			[]string{"7"}, image.Pt(800, 600)},
		{"fullscreen", []byte(`{"id":1,"type":"root","rect":{"x":0,"y":0,"width":800,"height":600},"nodes":[
			{"id":2,"type":"output","name":"eDP-1","rect":{"x":0,"y":0,"width":800,"height":600},"nodes":[
			 {"id":3,"type":"con","name":"content","focus":[4],"nodes":[
			  {"id":4,"type":"workspace","name":"1","focus":[6,5],"nodes":[
			   {"id":5,"type":"con","window":51,"rect":{"x":0,"y":0,"width":400,"height":600},"window_properties":{"class":"A"}},
			   {"id":6,"type":"con","window":61,"fullscreen_mode":1,"rect":{"x":0,"y":0,"width":800,"height":600},"window_properties":{"class":"B"}}],
			   "floating_nodes":[{"id":8,"type":"floating_con","nodes":[{"id":9,"type":"con","window":91,"rect":{"x":10,"y":10,"width":100,"height":100},"window_properties":{"class":"C"}}]}]}]}]}]}`),
			[]string{"6"}, image.Pt(800, 600)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ws, err := windowsFromTree(c.tree)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, w := range ws {
				ids = append(ids, w.ID)
			}
			var grabbed []string
			grab := func(ctx context.Context, outputs []Output, use func(string, *Frame)) error {
				for _, o := range outputs {
					grabbed = append(grabbed, o.Name)
					w, h := c.size.X, c.size.Y
					use(o.Name, &Frame{Width: w, Height: h, Stride: w * 4, Pix: make([]byte, w*h*4)})
				}
				return nil
			}
			be := WithScreenGrab(NewI3IPC(treeServer(t, c.tree)), grab)
			var got []string
			for id := range collect(t, be.Capture(context.Background(), ids, 416)) {
				got = append(got, id)
			}
			sort.Strings(got)
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("captured %v, want %v (outputs grabbed %v)", got, c.want, grabbed)
			}
		})
	}
}

// The X11 grab (injected by the daemon on i3) gives the root's pixels per
// output at scale 1, in R, G, B order here: the crop takes window 100.
func TestI3CaptureWithInjectedGrab(t *testing.T) {
	region := image.Rect(1920+100, 40, 1920+500, 340)
	paint := quadrants(region)
	sock := treeServer(t, swayTree("HDMI-1", 1920, 1920, 1080, region))
	grab := func(ctx context.Context, outputs []Output, use func(string, *Frame)) error {
		if len(outputs) != 1 || outputs[0] != (Output{Name: "HDMI-1", Rect: image.Rect(1920, 0, 3840, 1080)}) {
			t.Errorf("outputs %v", outputs)
		}
		f := &Frame{Width: 1920, Height: 1080, Stride: 1920 * 4, Pix: make([]byte, 1920*1080*4)}
		for y := 0; y < 1080; y++ {
			for x := 0; x < 1920; x++ {
				c := paint(1920+x, y)
				copy(f.Pix[y*f.Stride+4*x:], []byte{c.R, c.G, c.B, 0})
			}
		}
		use("HDMI-1", f)
		return nil
	}
	be := WithScreenGrab(NewI3IPC(sock), grab)
	p, ok := collect(t, be.Capture(context.Background(), []string{"100"}, 416))["100"]
	if !ok {
		t.Fatal("no picture")
	}
	if got := p.Img.Bounds().Size(); got != image.Pt(400, 300) {
		t.Fatalf("picture is %v, want 400×300", got)
	}
	checkQuadrants(t, p.Img)
}

// niri: a window on the active workspace of its output is cropped from that
// output's frame at its scale; a window on an inactive workspace or with no
// position gets no picture.
func TestNiriCapture(t *testing.T) {
	// eDP-1 at scale 1.5: logical 1920×1080 is a 2880×1620 buffer.
	// Window 12's tile is logical (0,30) 960×1050: buffer (0,45) 1440×1575.
	fc := newFakeCompositor(t,
		fakeOutput{name: "eDP-1", w: 2880, h: 1620, paint: quadrants(image.Rect(0, 45, 1440, 1620))},
		fakeOutput{name: "HDMI-A-1", w: 1920, h: 1080, paint: quadrants(image.Rect(400, 200, 1100, 700))},
	)
	fixture := fixtureReply(t)
	sock, _ := niriServer(t, func(req string) string {
		if req == `"Outputs"` {
			r := `{"Ok":{"Outputs":{
				"eDP-1":{"name":"eDP-1","logical":{"x":0,"y":0,"width":1920,"height":1080,"scale":1.5,"transform":"Normal"}},
				"HDMI-A-1":{"name":"HDMI-A-1","logical":{"x":1920,"y":0,"width":1920,"height":1080,"scale":1.0,"transform":"Normal"}}}}}`
			return strings.NewReplacer("\n", "", "\t", "").Replace(r)
		}
		return fixture(req)
	})
	be := WithScreenGrab(NewNiri(sock), WaylandScreencopy(fc.sock))
	pics := collect(t, be.Capture(context.Background(), []string{"12", "13", "14", "15"}, 416))
	var got []string
	for id := range pics {
		got = append(got, id)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != "12,14" {
		t.Fatalf("captured %v, want 12 and 14 (13's workspace is hidden, 15 has no place)", got)
	}
	if sz := pics["12"].Img.Bounds().Size(); sz != image.Pt(416, 455) {
		t.Errorf("window 12: %v, want 416×455", sz)
	}
	checkQuadrants(t, pics["12"].Img)
	checkQuadrants(t, pics["14"].Img)
}

// Detect gives sway and niri the screencopy grab when WAYLAND_DISPLAY is
// set; i3 gets none (the daemon injects the X11 one).
func TestDetectGrab(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	sway, _ := Detect(env(map[string]string{"SWAYSOCK": "/s", "WAYLAND_DISPLAY": "wayland-1", "XDG_RUNTIME_DIR": "/run/user/1000"}))
	if sway.(*i3Backend).grab == nil {
		t.Error("sway has no grab")
	}
	i3, _ := Detect(env(map[string]string{"I3SOCK": "/s"}))
	if i3.(*i3Backend).grab != nil {
		t.Error("i3 has a Wayland grab")
	}
	niri, _ := Detect(env(map[string]string{"NIRI_SOCKET": "/n", "WAYLAND_DISPLAY": "/abs/wayland-1"}))
	if niri.(*niriBackend).grab == nil {
		t.Error("niri has no grab")
	}
	if got := WaylandSocket(env(map[string]string{"WAYLAND_DISPLAY": "wayland-1", "XDG_RUNTIME_DIR": "/run/user/1000"})); got != "/run/user/1000/wayland-1" {
		t.Errorf("socket %q", got)
	}
	if got := WaylandSocket(env(map[string]string{"WAYLAND_DISPLAY": "/abs/w"})); got != "/abs/w" {
		t.Errorf("socket %q", got)
	}
}

// A window partly off its output (a niri column scrolled half out of view)
// gets no picture, so a whole snapshot taken earlier is kept.
func TestPartlyOffScreenKeepsSnapshot(t *testing.T) {
	fc := newFakeCompositor(t, fakeOutput{name: "eDP-1", w: 1920, h: 1080, paint: quadrants(image.Rect(0, 30, 960, 1080))})
	var mu sync.Mutex
	x := 0.0 // window 12's tile x in the workspace view
	sock, reqs := niriServer(t, func(req string) string {
		switch req {
		case `"Outputs"`:
			return `{"Ok":{"Outputs":{"eDP-1":{"name":"eDP-1","logical":{"x":0,"y":0,"width":1920,"height":1080,"scale":1.0,"transform":"Normal"}}}}}`
		case `"Workspaces"`:
			return `{"Ok":{"Workspaces":[{"id":1,"idx":1,"name":null,"output":"eDP-1","is_active":true,"is_focused":true}]}}`
		case `"Windows"`:
			mu.Lock()
			defer mu.Unlock()
			return fmt.Sprintf(`{"Ok":{"Windows":[{"id":12,"title":"t","app_id":"foot","workspace_id":1,"is_focused":true,`+
				`"layout":{"tile_size":[960.0,1050.0],"tile_pos_in_workspace_view":[%g,30.0]}}]}}`, x)
		}
		return `{"Err":"unexpected"}`
	})
	go func() { // the server records every request: keep it from blocking
		for range reqs {
		}
	}()
	be := WithScreenGrab(NewNiri(sock), WaylandScreencopy(fc.sock))
	landed := make(chan string, 4)
	s := NewSnapshots(func(ctx context.Context, ids []string) <-chan Picture { return be.Capture(ctx, ids, 416) }, time.Second)
	s.Grace, s.Settle = 0, 0
	s.OnPicture = func(id string) { landed <- id }
	s.SetWindows([]string{"12"})
	s.CaptureNow()
	select {
	case <-landed:
	case <-time.After(10 * time.Second):
		t.Fatal("no picture of the whole window")
	}
	whole, ok := s.Get("12")
	if !ok || whole.Bounds().Size() != image.Pt(416, 455) {
		t.Fatalf("whole window's picture: %v %v", ok, whole)
	}
	// Scrolled half out of view on the right; and on the left.
	for _, nx := range []float64{1440, -480} {
		mu.Lock()
		x = nx
		mu.Unlock()
		pics := collect(t, be.Capture(context.Background(), []string{"12"}, 416))
		if len(pics) != 0 {
			t.Fatalf("x=%v: a half-visible window got a picture %v", nx, pics["12"].Img.Bounds())
		}
	}
	// Through Snapshots: the whole snapshot stays.
	s.CaptureNow()
	time.Sleep(200 * time.Millisecond)
	if img, ok := s.Get("12"); !ok || img != whole {
		t.Fatal("the whole snapshot was replaced or dropped")
	}
}
