package main

import (
	"image"
	"image/color"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/kairos-io/sengu/pkg/guikit"
	"github.com/kairos-io/sengu/pkg/switcher"
)

var (
	themeOnce sync.Once
	theme     *guikit.Theme
)

// testTheme shares one shaper: parsing the fonts is the slow part.
func testTheme() *guikit.Theme {
	themeOnce.Do(func() { theme = guikit.NewTheme() })
	return theme
}

// fakeLooks names apps from a table and draws generated icons for the
// apps that have a colour.
type fakeLooks struct {
	names  map[string]string
	colors map[string][2]color.NRGBA
}

func (l fakeLooks) Name(id string) string {
	if n, ok := l.names[id]; ok {
		return n
	}
	return prettyAppID(id)
}

func (l fakeLooks) Icon(id string, px int) (image.Image, bool) {
	c, ok := l.colors[id]
	if !ok {
		return nil, false
	}
	return testIcon(px, c), true
}

// testIcon is a rounded square with a gradient and a white ring, as the
// mock's icons.
func testIcon(px int, c [2]color.NRGBA) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, px, px))
	rad := float64(px) * 20 / 84
	inside := func(x, y float64) bool {
		cx := math.Max(rad, math.Min(float64(px)-rad, x))
		cy := math.Max(rad, math.Min(float64(px)-rad, y))
		return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= rad*rad
	}
	mid := float64(px) / 2
	for y := range px {
		for x := range px {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			if !inside(fx, fy) {
				continue
			}
			t := (fx + fy) / float64(2*px)
			mix := func(a, b uint8) uint8 { return uint8(float64(a)*(1-t) + float64(b)*t) }
			col := color.NRGBA{R: mix(c[0].R, c[1].R), G: mix(c[0].G, c[1].G), B: mix(c[0].B, c[1].B), A: 0xff}
			d := math.Hypot(fx-mid, fy-mid)
			if math.Abs(d-float64(px)*0.24) < float64(px)*0.035 {
				col = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
			}
			img.SetNRGBA(x, y, col)
		}
	}
	return img
}

// mockApps is the mock's seven apps, Terminal focused; Firefox has three
// windows.
func mockApps() ([]switcher.App, fakeLooks) {
	type a struct {
		id, name string
		c        [2]uint32
		wins     [][2]string
	}
	list := []a{
		{"foot", "Terminal", [2]uint32{0x3b3a36, 0x1d1c19}, [][2]string{{"sengu — ~/git", "1"}, {"htop", "3"}}},
		{"firefox", "Firefox", [2]uint32{0xff9a3c, 0xd9480f}, [][2]string{{"Sengu user guide", "1"}, {"kairos-io/sengu: Pull requests", "2"}, {"Private Browsing", "2"}}},
		{"org.gnome.Nautilus", "Files", [2]uint32{0x7fb6e8, 0x3c78b4}, [][2]string{{"Downloads", "1"}}},
		{"code", "Code", [2]uint32{0x4dbf95, 0x1e7a5a}, [][2]string{{"ui.go — sengu", "2"}, {"AGENTS.md — sengu", "2"}}},
		{"music", "Music", [2]uint32{0xd69adb, 0x8a4a9c}, [][2]string{{"Now playing", "3"}}},
		{"mail", "Mail", [2]uint32{0x86d6dc, 0x2f8f99}, [][2]string{{"Inbox", "1"}}},
		{"sengu-system", "Sengu System", [2]uint32{0xd9a35b, 0x9c6b25}, [][2]string{{"Updates", "1"}}},
	}
	looks := fakeLooks{names: map[string]string{}, colors: map[string][2]color.NRGBA{}}
	var apps []switcher.App
	for _, x := range list {
		looks.names[x.id] = x.name
		looks.colors[x.id] = [2]color.NRGBA{guikit.RGB(x.c[0]), guikit.RGB(x.c[1])}
		app := switcher.App{ID: x.id}
		for k, w := range x.wins {
			app.Windows = append(app.Windows, switcher.Window{ID: x.id + "-" + string(rune('a'+k)), AppID: x.id, Title: w[0], Workspace: w[1]})
		}
		apps = append(apps, app)
	}
	return apps, looks
}

type harness struct {
	t    *testing.T
	u    *UI
	apps []switcher.App
	sel  switcher.Selection
	pics map[string]image.Image
	r    input.Router
	ops  op.Ops
	size image.Point

	keys   []switcher.Key
	hovers []switcher.Selection
	clicks []switcher.Selection
}

func newHarness(t *testing.T, apps []switcher.App, looks Looks, sel switcher.Selection) *harness {
	h := &harness{t: t, apps: apps, sel: sel, size: image.Pt(windowW, windowH)}
	h.u = NewUI(testTheme(), guikit.SenguPalette(true), looks)
	h.u.transparent = true
	h.u.onKey = func(k switcher.Key) { h.keys = append(h.keys, k) }
	h.u.onHover = func(s switcher.Selection) { h.hovers = append(h.hovers, s) }
	h.u.onClick = func(s switcher.Selection) { h.clicks = append(h.clicks, s) }
	return h
}

func (h *harness) gtx() layout.Context {
	h.ops.Reset()
	return layout.Context{
		Ops:         &h.ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(h.size),
		Now:         time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC),
		Source:      h.r.Source(),
	}
}

func (h *harness) frame() {
	h.u.Layout(h.gtx(), h.apps, h.sel, h.pics)
	h.r.Frame(&h.ops)
}

func (h *harness) frames(n int) {
	for range n {
		h.frame()
	}
}

func TestKeyOf(t *testing.T) {
	for _, c := range []struct {
		e    key.Event
		want switcher.Key
		ok   bool
	}{
		{key.Event{Name: key.NameTab, Modifiers: key.ModAlt, State: key.Press}, switcher.Key{Code: switcher.KeyTab}, true},
		{key.Event{Name: key.NameTab, Modifiers: key.ModAlt | key.ModShift, State: key.Press}, switcher.Key{Code: switcher.KeyShiftTab}, true},
		{key.Event{Name: key.NameTab, State: key.Release}, switcher.Key{}, false},
		{key.Event{Name: key.NameAlt, State: key.Release}, switcher.Key{Code: switcher.KeyAlt, Release: true}, true},
		{key.Event{Name: key.NameAlt, State: key.Press}, switcher.Key{}, false},
		{key.Event{Name: "`", Modifiers: key.ModAlt, State: key.Press}, switcher.Key{Code: switcher.KeyAboveTab}, true},
		{key.Event{Name: "\\", Modifiers: key.ModAlt, State: key.Press}, switcher.Key{Code: switcher.KeyAboveTab}, true},
		{key.Event{Name: key.NameDownArrow, State: key.Press}, switcher.Key{Code: switcher.KeyDown}, true},
		{key.Event{Name: key.NameUpArrow, State: key.Press}, switcher.Key{Code: switcher.KeyUp}, true},
		{key.Event{Name: key.NameLeftArrow, State: key.Press}, switcher.Key{Code: switcher.KeyLeft}, true},
		{key.Event{Name: key.NameRightArrow, State: key.Press}, switcher.Key{Code: switcher.KeyRight}, true},
		{key.Event{Name: "W", Modifiers: key.ModAlt, State: key.Press}, switcher.Key{Code: switcher.KeyW}, true},
		{key.Event{Name: "Q", Modifiers: key.ModAlt, State: key.Press}, switcher.Key{Code: switcher.KeyQ}, true},
		{key.Event{Name: key.NameEscape, State: key.Press}, switcher.Key{Code: switcher.KeyEsc}, true},
		{key.Event{Name: "A", State: key.Press}, switcher.Key{}, false},
	} {
		got, ok := keyOf(c.e)
		if got != c.want || ok != c.ok {
			t.Errorf("keyOf(%v %v %v) = %v %v, want %v %v", c.e.Name, c.e.Modifiers, c.e.State, got, ok, c.want, c.ok)
		}
	}
}

// The window's keys reach onKey with Alt held, and Alt's release too.
func TestKeysReachTheSession(t *testing.T) {
	apps, looks := mockApps()
	h := newHarness(t, apps, looks, switcher.Selection{App: 1})
	h.frames(1)
	h.r.Queue(
		key.Event{Name: key.NameTab, Modifiers: key.ModAlt, State: key.Press},
		key.Event{Name: key.NameTab, Modifiers: key.ModAlt, State: key.Release},
		key.Event{Name: key.NameTab, Modifiers: key.ModAlt | key.ModShift, State: key.Press},
		key.Event{Name: "`", Modifiers: key.ModAlt, State: key.Press},
		key.Event{Name: "W", Modifiers: key.ModAlt, State: key.Press},
		key.Event{Name: key.NameAlt, Modifiers: key.ModAlt, State: key.Release},
	)
	h.frames(2)
	want := []switcher.Key{{Code: switcher.KeyTab}, {Code: switcher.KeyShiftTab}, {Code: switcher.KeyAboveTab},
		{Code: switcher.KeyW}, {Code: switcher.KeyAlt, Release: true}}
	if !reflect.DeepEqual(h.keys, want) {
		t.Fatalf("keys %v, want %v", h.keys, want)
	}
}

// center is the middle of the hit for sel.
func (h *harness) center(sel switcher.Selection) f32.Point {
	h.t.Helper()
	for _, x := range h.u.hits {
		if x.sel == sel {
			c := x.r.Min.Add(x.r.Max).Div(2)
			return f32.Pt(float32(c.X), float32(c.Y))
		}
	}
	h.t.Fatalf("no tile or card for %+v", sel)
	return f32.Point{}
}

// Moving over a tile or a card selects it; a click picks it. The pointer
// that is over the panel when it appears selects nothing.
func TestHoverAndClick(t *testing.T) {
	apps, looks := mockApps()
	h := newHarness(t, apps, looks, switcher.Selection{App: 1})
	h.frames(1)
	tile := h.center(switcher.Selection{App: 3})
	card := h.center(switcher.Selection{App: 1, Window: 2, InWindows: true})
	h.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: tile})
	h.frames(1)
	h.hovers = nil
	h.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: tile.Add(f32.Pt(2, 0))})
	h.frames(1)
	if len(h.hovers) != 0 {
		t.Fatalf("a move inside the same tile selected again: %v", h.hovers)
	}
	h.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: card})
	h.frames(1)
	if want := []switcher.Selection{{App: 1, Window: 2, InWindows: true}}; !reflect.DeepEqual(h.hovers, want) {
		t.Fatalf("hovers %v, want %v", h.hovers, want)
	}
	h.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Position: tile, Buttons: pointer.ButtonPrimary},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: tile},
	)
	h.frames(2)
	if want := []switcher.Selection{{App: 3}}; !reflect.DeepEqual(h.clicks, want) {
		t.Fatalf("clicks %v, want %v", h.clicks, want)
	}
}

// Every panel fits the window: the transparent window's size is fixed.
func TestPanelFitsWindow(t *testing.T) {
	apps, looks := mockApps()
	many := manyApps(20)
	for _, c := range []struct {
		name string
		apps []switcher.App
		sel  switcher.Selection
	}{
		{"mock", apps, switcher.Selection{App: 1}},
		{"one", apps[:1], switcher.Selection{App: 0, InWindows: true}},
		{"many", many, switcher.Selection{App: 15}},
		{"many windows", []switcher.App{manyWindows(9)}, switcher.Selection{App: 0, Window: 8, InWindows: true}},
	} {
		h := newHarness(t, c.apps, looks, c.sel)
		h.frames(1)
		p := h.u.Panel()
		if p.Dx() > maxPanelW || p.Dy() > panelMaxH || p.Min.X < shadowM || p.Min.Y < shadowM {
			t.Errorf("%s: panel %v, want inside %dx%d with the shadow margin", c.name, p, windowW, windowH)
		}
	}
}

// Twenty apps: the tiles shrink to 56 dp and the row scrolls to the
// selection, which stays whole in view.
func TestManyAppsShrinkAndScroll(t *testing.T) {
	_, looks := mockApps()
	h := newHarness(t, manyApps(20), looks, switcher.Selection{App: 17})
	h.frames(1)
	var r image.Rectangle
	for _, x := range h.u.hits {
		if x.sel == (switcher.Selection{App: 17}) {
			r = x.r
		}
	}
	if r.Dx() != tileIconMin+2*tilePad {
		t.Fatalf("selected tile %v, want %d wide (56 dp icons)", r, tileIconMin+2*tilePad)
	}
	p := h.u.Panel()
	if r.Min.X < p.Min.X+panelPad || r.Max.X > p.Max.X-panelPad {
		t.Fatalf("selected tile %v is not in view in %v", r, p)
	}
	// Nine apps fit at a smaller size, unscrolled.
	h = newHarness(t, manyApps(9), looks, switcher.Selection{App: 1})
	h.frames(1)
	if h.u.appScroll != 0 {
		t.Fatalf("nine apps scrolled by %d", h.u.appScroll)
	}
	if w := h.u.hits[0].r.Dx(); w >= tileIcon+2*tilePad || w <= tileIconMin+2*tilePad {
		t.Fatalf("nine apps: tile %d wide, want between the sizes", w)
	}
}

func manyApps(n int) []switcher.App {
	names := []string{"firefox", "foot", "org.gnome.Nautilus", "code", "music", "mail", "sengu-system", "gimp",
		"inkscape", "org.libreoffice.Writer", "thunderbird", "vlc", "steam", "discord", "obsidian", "spotify",
		"blender", "krita", "chromium", "zed", "calculator", "maps"}
	var apps []switcher.App
	for i := range n {
		id := names[i%len(names)]
		apps = append(apps, switcher.App{ID: id, Windows: []switcher.Window{{ID: id + "-1", AppID: id, Title: id, Workspace: "1"}}})
		if i%3 == 0 {
			apps[i].Windows = append(apps[i].Windows, switcher.Window{ID: id + "-2", AppID: id, Title: id + " 2", Workspace: "2"})
		}
	}
	return apps
}

func manyWindows(n int) switcher.App {
	a := switcher.App{ID: "foot"}
	for i := range n {
		a.Windows = append(a.Windows, switcher.Window{ID: string(rune('a' + i)), AppID: "foot", Title: "term", Workspace: "1"})
	}
	return a
}

func TestWorkspaceBadge(t *testing.T) {
	for _, c := range []struct {
		w    switcher.Window
		want string
	}{
		{switcher.Window{Workspace: "2"}, "Workspace 2"},
		{switcher.Window{Workspace: "3: web"}, "Workspace 3: web"},
		{switcher.Window{Workspace: "1", Scratchpad: true}, "Hidden"},
		{switcher.Window{Minimized: true}, "Hidden"},
		{switcher.Window{}, ""},
	} {
		if got := workspaceBadge(c.w); got != c.want {
			t.Errorf("badge(%+v) = %q, want %q", c.w, got, c.want)
		}
	}
}

func TestPrettyAppID(t *testing.T) {
	for id, want := range map[string]string{"org.gnome.Nautilus": "Nautilus", "foot": "Foot", "": "", "a.": "A."} {
		if got := prettyAppID(id); got != want {
			t.Errorf("prettyAppID(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestPictureStore(t *testing.T) {
	s := newPictureStore()
	old := image.NewRGBA(image.Rect(0, 0, 1, 1))
	newer := image.NewRGBA(image.Rect(0, 0, 2, 2))
	t0 := time.Unix(100, 0)
	if !s.put(switcher.Picture{WindowID: "a", Img: newer, At: t0.Add(time.Second)}) {
		t.Fatal("first picture refused")
	}
	if s.put(switcher.Picture{WindowID: "a", Img: old, At: t0}) {
		t.Fatal("an older picture replaced a newer one")
	}
	if s.put(switcher.Picture{WindowID: "b"}) {
		t.Fatal("a picture with no image was kept")
	}
	apps := []switcher.App{{ID: "x", Windows: []switcher.Window{{ID: "a"}, {ID: "c"}}}}
	if got := s.forApps(apps); len(got) != 1 || got["a"] != image.Image(newer) {
		t.Fatalf("forApps = %v", got)
	}
	s.keep(map[string]bool{"c": true})
	if got := s.forApps(apps); len(got) != 0 {
		t.Fatalf("a closed window's picture is kept: %v", got)
	}
}

// A hide leaves the kept window holding no picture: not in its last view,
// not in the UI's image cache.
func TestHideForgetsPictures(t *testing.T) {
	apps, looks := mockApps()
	h := newHarness(t, apps, looks, switcher.Selection{App: 1})
	pic := image.NewRGBA(image.Rect(0, 0, 8, 6))
	h.pics = map[string]image.Image{"firefox-a": pic}
	h.frames(1)
	if _, ok := h.u.imgs[image.Image(pic)]; !ok {
		t.Fatal("the drawn picture is not in the cache")
	}
	cur := winCmd{seq: 3, show: true, visible: true, view: view{apps: apps, pics: h.pics}}
	forgetView(&cur, h.u, &h.ops)
	if cur.view.pics != nil || cur.view.apps != nil || cur.show {
		t.Fatalf("the view is kept: %+v", cur)
	}
	if len(h.u.imgs) != 0 || len(h.u.used) != 0 {
		t.Fatalf("the image cache keeps %d images", len(h.u.imgs))
	}
}
