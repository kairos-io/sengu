package main

import (
	"hash/fnv"
	"image"
	"image/color"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/kairos-io/sengu/pkg/guikit"
	"github.com/kairos-io/sengu/pkg/i18n"
	"github.com/kairos-io/sengu/pkg/switcher"
)

// The panel's measures, in dp, from board D of the mock-ups (the Hybrid
// board of "Sengu window switcher — mocks").
const (
	panelPad    = 22 // the panel's padding
	panelRadius = 30
	shadowM     = 40 // the clear margin around the panel for its shadow

	tileIcon    = 84 // an app's icon, at most
	tileIconMin = 56 // ... and at least, before the row scrolls
	tilePad     = 12 // around the icon: a 108 dp cell for an 84 dp icon
	tileGap     = 12
	tileRadius  = 22
	dotSize     = 5
	dotGap      = 4
	maxDots     = 3

	nameRowH = 26 // the selected app's name and its count
	nameGap  = 10 // between the tiles and the name

	cardW      = 208 // a window's picture
	cardH      = 132
	cardPad    = 7 // around the picture, inside the selection ring
	cardGap    = 14
	cardRadius = 10
	cardRing   = 16 // the ring's corner around a card
	labelGap   = 9  // between the picture and the title
	labelH     = 16

	lowerTop    = 18 // the window row's section: top padding
	lowerBottom = 16
	hintGap     = 12 // between the cards and the key hints

	ringWidth = 1.5

	minPanelW = 480
	maxPanelW = 960 // wider, the tiles shrink, then the rows scroll
)

// The window's size: the widest panel plus the shadow margin, and the
// tallest (84 dp tiles) likewise. The transparent window is this size; the
// panel is centred in it and is the window geometry.
const (
	panelMaxH = panelPad + tilePad + tileIcon + 8 + dotSize + 8 + nameGap + nameRowH + 12 + 1 +
		lowerTop + cardPad + cardH + labelGap + labelH + 9 + hintGap + 24 + lowerBottom
	windowW = maxPanelW + 2*shadowM
	windowH = panelMaxH + 2*shadowM
)

// Text styles: Inter throughout, as the mock.
var (
	stAppName = guikit.Style{Face: guikit.FaceBody, Weight: font.SemiBold, Size: 17}
	stCount   = guikit.Style{Face: guikit.FaceBody, Weight: font.Normal, Size: 13}
	stTitle   = guikit.Style{Face: guikit.FaceBody, Weight: font.Normal, Size: 13}
	stTitleB  = guikit.Style{Face: guikit.FaceBody, Weight: font.SemiBold, Size: 13}
	stBadge   = guikit.Style{Face: guikit.FaceBody, Weight: font.Normal, Size: 11}
	stHint    = guikit.Style{Face: guikit.FaceBody, Weight: font.Normal, Size: 12}
	stKey     = guikit.Style{Face: guikit.FaceBody, Weight: font.SemiBold, Size: 11}
	stLetter  = guikit.Style{Face: guikit.FaceBody, Weight: font.SemiBold, Size: 34}
)

// Looks gives an app's name and icon by app ID: from the desktop entries
// and the icon theme in the program, fakes in the tests.
type Looks interface {
	// Name is the app's name to show.
	Name(appID string) string
	// Icon is the app's icon at px pixels, or false while it loads or
	// when there is none (the UI then draws a letter tile).
	Icon(appID string, px int) (image.Image, bool)
}

// UI draws one view of the switcher and turns its input into the
// switcher's keys and picks. It never reads the session: the daemon hands
// it the apps, the selection and the pictures.
type UI struct {
	th    *guikit.Theme
	pal   guikit.Palette
	looks Looks
	// transparent draws the floating panel (rounded, shadowed) inside a
	// clear window; otherwise the window is the panel (i3).
	transparent bool

	// onKey, onHover and onClick are where the input goes.
	onKey   func(switcher.Key)
	onHover func(switcher.Selection)
	onClick func(switcher.Selection)

	panel image.Rectangle
	hits  []hit
	// hovered and pressed are indexes into hits, -1 for none.
	hovered, pressed int

	appScroll, cardScroll int
	cardsOf               string // the app whose cards cardScroll is for

	imgs map[image.Image]paint.ImageOp
	used map[image.Image]bool
}

// hit is a tile or a card's place in the window, for the pointer.
type hit struct {
	r   image.Rectangle
	sel switcher.Selection
}

// NewUI makes a UI with the palette pal.
func NewUI(th *guikit.Theme, pal guikit.Palette, looks Looks) *UI {
	return &UI{th: th, pal: pal, looks: looks, transparent: transparent, hovered: -1, pressed: -1,
		imgs: map[image.Image]paint.ImageOp{}, used: map[image.Image]bool{}}
}

// Forget drops the images of the last frame: the pictures of windows
// that may have closed since are no longer referenced (nor their GPU
// copies, once the image ops go). The hidden window calls it on a hide.
func (u *UI) Forget() {
	clear(u.imgs)
	clear(u.used)
}

// Panel is the panel's rectangle in the window, in pixels, after a frame.
func (u *UI) Panel() image.Rectangle { return u.panel }

// geometry is one frame's measures, in pixels.
type geometry struct {
	icon, cell, gap, tileH int
	tilesW, avail          int
	cardsW, cardBlockH     int
	hint                   op.CallOp
	hintSize               image.Point
	w, h                   int
}

func (u *UI) measure(gtx layout.Context, apps []switcher.App, sel switcher.Selection) geometry {
	var g geometry
	pad := guikit.Dp(gtx, panelPad)
	g.gap = guikit.Dp(gtx, tileGap)
	g.avail = guikit.Dp(gtx, maxPanelW) - 2*pad
	n := max(1, len(apps))
	// Tiles shrink from 84 toward 56 dp to fit, then the row scrolls.
	tp := guikit.Dp(gtx, tilePad)
	g.icon = guikit.Dp(gtx, tileIcon)
	if fit := (g.avail-(n-1)*g.gap)/n - 2*tp; fit < g.icon {
		g.icon = max(fit, guikit.Dp(gtx, tileIconMin))
	}
	g.cell = g.icon + 2*tp
	g.tilesW = n*g.cell + (n-1)*g.gap
	g.tileH = tp + g.icon + guikit.Dp(gtx, 8) + guikit.Dp(gtx, dotSize) + guikit.Dp(gtx, 8)

	m := 1
	if sel.App >= 0 && sel.App < len(apps) {
		m = max(1, len(apps[sel.App].Windows))
	}
	cw := guikit.Dp(gtx, cardW+2*cardPad)
	g.cardsW = m*cw + (m-1)*guikit.Dp(gtx, cardGap)
	g.cardBlockH = guikit.Dp(gtx, cardPad+cardH+labelGap+labelH+9)

	rec := op.Record(gtx.Ops)
	hg := gtx
	hg.Constraints = layout.Constraints{Max: image.Pt(g.avail, guikit.Dp(gtx, 40))}
	d := u.hints(hg)
	g.hint, g.hintSize = rec.Stop(), d.Size

	inner := max(min(g.tilesW, g.avail), min(g.cardsW, g.avail), g.hintSize.X)
	g.w = min(max(inner+2*pad, guikit.Dp(gtx, minPanelW)), guikit.Dp(gtx, maxPanelW))
	g.h = pad + g.tileH + guikit.Dp(gtx, nameGap) + guikit.Dp(gtx, nameRowH) + guikit.Dp(gtx, 12) + max(1, guikit.Dp(gtx, 1)) +
		guikit.Dp(gtx, lowerTop) + g.cardBlockH + guikit.Dp(gtx, hintGap) + g.hintSize.Y + guikit.Dp(gtx, lowerBottom)
	return g
}

// Layout draws the switcher in the window and handles its input: the
// panel with the apps' tiles, the selected app's window cards and the key
// hints. pics holds the pictures by window ID; a window without one shows
// its app's icon.
func (u *UI) Layout(gtx layout.Context, apps []switcher.App, sel switcher.Selection, pics map[string]image.Image) layout.Dimensions {
	u.handleKeys(gtx)
	u.handlePointer(gtx)
	for k := range u.used {
		delete(u.used, k)
	}

	win := gtx.Constraints.Max
	g := u.measure(gtx, apps, sel)
	if u.transparent {
		x, y := (win.X-g.w)/2, (win.Y-g.h)/2
		u.panel = image.Rect(x, y, x+g.w, y+g.h)
	} else {
		u.panel = image.Rect(0, 0, g.w, g.h)
	}
	u.drawPanel(gtx)
	u.hits = u.hits[:0]

	pad := guikit.Dp(gtx, panelPad)
	p := u.panel
	y := p.Min.Y + pad
	u.tiles(gtx, g, apps, sel, image.Pt(p.Min.X+pad, y), g.w-2*pad)
	y += g.tileH + guikit.Dp(gtx, nameGap)
	u.nameRow(gtx, apps, sel, image.Rect(p.Min.X, y, p.Max.X, y+guikit.Dp(gtx, nameRowH)))
	y += guikit.Dp(gtx, nameRowH) + guikit.Dp(gtx, 12)

	// The window row's section: a darker band with a line above it, to
	// the panel's rounded bottom.
	lower := image.Rect(p.Min.X, y, p.Max.X, p.Max.Y)
	st := clip.UniformRRect(p, u.radius(gtx)).Push(gtx.Ops)
	guikit.FillRect(gtx, lower, u.lowerColor())
	guikit.FillRect(gtx, image.Rect(p.Min.X, y, p.Max.X, y+max(1, guikit.Dp(gtx, 1))), guikit.Over(u.pal.Group, u.pal.Text, 0.08))
	st.Pop()
	y += max(1, guikit.Dp(gtx, 1)) + guikit.Dp(gtx, lowerTop)
	u.cards(gtx, g, apps, sel, pics, image.Pt(p.Min.X+pad, y), g.w-2*pad)
	y += g.cardBlockH + guikit.Dp(gtx, hintGap)
	o := op.Offset(image.Pt(p.Min.X+(g.w-g.hintSize.X)/2, y)).Push(gtx.Ops)
	g.hint.Add(gtx.Ops)
	o.Pop()

	// One pointer target over the panel; the hits say what is where.
	area := clip.Rect(p).Push(gtx.Ops)
	event.Op(gtx.Ops, u)
	area.Pop()

	for k := range u.imgs {
		if !u.used[k] {
			delete(u.imgs, k)
		}
	}
	return layout.Dimensions{Size: win}
}

func (u *UI) radius(gtx layout.Context) int {
	if !u.transparent {
		return 0
	}
	return guikit.Dp(gtx, panelRadius)
}

// panelColor is the panel's surface: a little translucent when it floats.
func (u *UI) panelColor() color.NRGBA {
	c := u.pal.Group
	if u.transparent {
		c = guikit.Alpha(c, 0.97)
	}
	return c
}

// lowerColor is the window row's band: the page colour over the surface.
func (u *UI) lowerColor() color.NRGBA {
	c := guikit.Over(u.pal.Group, u.pal.Window, 0.55)
	if u.transparent {
		c = guikit.Alpha(c, 0.97)
	}
	return c
}

// drawPanel draws the panel's shadow, surface and outline at u.panel.
func (u *UI) drawPanel(gtx layout.Context) {
	r := u.panel
	if !u.transparent {
		// The whole window, also any part beside the panel until the
		// window takes the panel's size.
		guikit.FillRect(gtx, image.Rectangle{Max: gtx.Constraints.Max}, u.pal.Group)
		guikit.StrokeRRect(gtx, r, 0, float32(max(1, guikit.Dp(gtx, 1))), u.pal.Divider)
		return
	}
	rad := u.radius(gtx)
	// A soft shadow, as the launcher's: rings growing out from the panel,
	// a little lower, each fainter.
	const rings = 16
	off := guikit.Dp(gtx, 12)
	for i := rings; i >= 1; i-- {
		gr := guikit.Dp(gtx, float32(i)*1.8)
		sr := r.Add(image.Pt(0, off)).Inset(-gr)
		a := 0.06 * float32(rings-i+1) / rings
		guikit.FillRRect(gtx, sr, rad+gr, color.NRGBA{A: uint8(a * 255)})
	}
	guikit.FillRRect(gtx, r.Inset(-1), rad+1, color.NRGBA{A: 0x40})
	guikit.FillRRect(gtx, r, rad, u.panelColor())
	guikit.StrokeRRect(gtx, r, rad, 1, guikit.Over(u.pal.Group, u.pal.Text, 0.12))
}

// ring draws the selection: a tint of the text colour with a ring in the
// accent.
func (u *UI) ring(gtx layout.Context, r image.Rectangle, rad int) {
	guikit.FillRRect(gtx, r, rad, guikit.Over(u.pal.Group, u.pal.Text, 0.14))
	guikit.StrokeRRect(gtx, r, rad, guikit.Fdp(gtx, ringWidth), guikit.Alpha(u.pal.Accent, 0.6))
}

// soft marks the app whose windows are selected.
func (u *UI) soft(gtx layout.Context, r image.Rectangle, rad int) {
	guikit.FillRRect(gtx, r, rad, guikit.Over(u.pal.Group, u.pal.Text, 0.07))
}

// reveal scrolls *scroll so that [a, b) is in a view of width view, of a
// row of width total.
func reveal(scroll *int, a, b, view, total int) {
	if a < *scroll {
		*scroll = a
	}
	if b > *scroll+view {
		*scroll = b - view
	}
	*scroll = max(0, min(*scroll, total-view))
}

// tiles draws the app row at at, width w: centred when it fits, scrolled
// to the selection when it does not.
func (u *UI) tiles(gtx layout.Context, g geometry, apps []switcher.App, sel switcher.Selection, at image.Point, w int) {
	x0 := at.X + (w-g.tilesW)/2
	if g.tilesW > w {
		a := sel.App * (g.cell + g.gap)
		reveal(&u.appScroll, a, a+g.cell, w, g.tilesW)
		x0 = at.X - u.appScroll
	} else {
		u.appScroll = 0
	}
	view := image.Rect(at.X, at.Y, at.X+w, at.Y+g.tileH)
	defer clip.Rect(view).Push(gtx.Ops).Pop()
	tp := guikit.Dp(gtx, tilePad)
	rad := guikit.Dp(gtx, tileRadius)
	for i, a := range apps {
		r := image.Rect(x0+i*(g.cell+g.gap), at.Y, x0+i*(g.cell+g.gap)+g.cell, at.Y+g.tileH)
		if !r.Overlaps(view) {
			continue
		}
		if i == sel.App {
			if sel.InWindows {
				u.soft(gtx, r, rad)
			} else {
				u.ring(gtx, r, rad)
			}
		}
		u.hits = append(u.hits, hit{r: r.Intersect(view), sel: switcher.Selection{App: i}})
		icon := image.Rect(r.Min.X+tp, r.Min.Y+tp, r.Min.X+tp+g.icon, r.Min.Y+tp+g.icon)
		u.appIcon(gtx, a.ID, icon)
		// Up to three dots for the app's windows.
		n := min(len(a.Windows), maxDots)
		ds, dg := guikit.Dp(gtx, dotSize), guikit.Dp(gtx, dotGap)
		dw := n*ds + (n-1)*dg
		dx := r.Min.X + (g.cell-dw)/2
		dy := icon.Max.Y + guikit.Dp(gtx, 8)
		for k := range n {
			d := image.Rect(dx+k*(ds+dg), dy, dx+k*(ds+dg)+ds, dy+ds)
			guikit.FillRRect(gtx, d, ds/2, guikit.Alpha(u.pal.Text2, 0.8))
		}
	}
}

// appIcon draws an app's icon in r: the theme's, or a letter tile.
func (u *UI) appIcon(gtx layout.Context, appID string, r image.Rectangle) {
	if u.looks != nil {
		if img, ok := u.looks.Icon(appID, r.Dx()); ok && img != nil {
			u.drawImage(gtx, img, r, false)
			return
		}
	}
	u.letterTile(gtx, appID, r)
}

// tileColors are the letter tiles' gradients, as the mock's icons.
var tileColors = [][2]color.NRGBA{
	{guikit.RGB(0xff9a3c), guikit.RGB(0xd9480f)}, // orange
	{guikit.RGB(0x7fb6e8), guikit.RGB(0x3c78b4)}, // blue
	{guikit.RGB(0x4dbf95), guikit.RGB(0x1e7a5a)}, // green
	{guikit.RGB(0xd69adb), guikit.RGB(0x8a4a9c)}, // violet
	{guikit.RGB(0x86d6dc), guikit.RGB(0x2f8f99)}, // teal
	{guikit.RGB(0xd9a35b), guikit.RGB(0x9c6b25)}, // amber
	{guikit.RGB(0x5d574b), guikit.RGB(0x2a2620)}, // graphite
}

// letterTile is an app with no icon: its name's first letter on a
// gradient that the app ID picks.
func (u *UI) letterTile(gtx layout.Context, appID string, r image.Rectangle) {
	h := fnv.New32a()
	h.Write([]byte(appID))
	c := tileColors[h.Sum32()%uint32(len(tileColors))]
	rad := r.Dx() * 20 / 84
	st := clip.UniformRRect(r, rad).Push(gtx.Ops)
	paint.LinearGradientOp{
		Stop1: f32.Pt(float32(r.Min.X), float32(r.Min.Y)), Color1: c[0],
		Stop2: f32.Pt(float32(r.Min.X)+float32(r.Dx())*0.4, float32(r.Max.Y)), Color2: c[1],
	}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	st.Pop()
	name := appID
	if u.looks != nil {
		name = u.looks.Name(appID)
	}
	letter, _ := utf8.DecodeRuneInString(name)
	if letter == utf8.RuneError {
		return
	}
	s := stLetter
	s.Size = unit.Sp(float32(s.Size) * float32(r.Dx()) / float32(guikit.Dp(gtx, tileIcon)))
	lg := gtx
	lg.Constraints = layout.Exact(r.Size())
	o := op.Offset(r.Min).Push(gtx.Ops)
	layout.Center.Layout(lg, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return widget.Label{MaxLines: 1}.Layout(gtx, u.th.Shaper, s.Font(), s.Size,
			string(unicode.ToUpper(letter)), guikit.Material(gtx, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}))
	})
	o.Pop()
}

// drawImage draws img in r: scaled to fit (an icon), or to cover r from
// the top (a window's picture).
func (u *UI) drawImage(gtx layout.Context, img image.Image, r image.Rectangle, cover bool) {
	io, ok := u.imgs[img]
	if !ok {
		io = paint.NewImageOp(img)
		u.imgs[img] = io
	}
	u.used[img] = true
	sz := img.Bounds().Size()
	if sz.X <= 0 || sz.Y <= 0 {
		return
	}
	sx, sy := float32(r.Dx())/float32(sz.X), float32(r.Dy())/float32(sz.Y)
	s := min(sx, sy)
	if cover {
		s = max(sx, sy)
	}
	w, h := float32(sz.X)*s, float32(sz.Y)*s
	off := f32.Pt(float32(r.Min.X)+(float32(r.Dx())-w)/2, float32(r.Min.Y))
	if !cover {
		off.Y += (float32(r.Dy()) - h) / 2
	}
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	defer op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(s, s)).Offset(off)).Push(gtx.Ops).Pop()
	io.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// nameRow is the selected app's name and, with more than one, its number
// of windows.
func (u *UI) nameRow(gtx layout.Context, apps []switcher.App, sel switcher.Selection, r image.Rectangle) {
	if sel.App < 0 || sel.App >= len(apps) {
		return
	}
	a := apps[sel.App]
	name := a.ID
	if u.looks != nil {
		name = u.looks.Name(a.ID)
	}
	count := ""
	if n := len(a.Windows); n > 1 {
		count = i18n.Nf("%d window", "%d windows", n, n)
	}
	avail := r.Dx() - 2*guikit.Dp(gtx, panelPad)
	gtx.Constraints = layout.Constraints{Max: image.Pt(avail, r.Dy())}
	var countCall op.CallOp
	var countSize image.Point
	countBase := 0
	if count != "" {
		rec := op.Record(gtx.Ops)
		d := widget.Label{MaxLines: 1}.Layout(gtx, u.th.Shaper, stCount.Font(), stCount.Size, count, guikit.Material(gtx, u.pal.Dim))
		countCall, countSize, countBase = rec.Stop(), d.Size, d.Baseline
		countSize.X += guikit.Dp(gtx, 10)
	}
	ng := gtx
	ng.Constraints.Max.X = max(0, avail-countSize.X)
	rec := op.Record(gtx.Ops)
	nd := widget.Label{MaxLines: 1, Truncator: "…"}.Layout(ng, u.th.Shaper, stAppName.Font(), stAppName.Size, name, guikit.Material(gtx, u.pal.Text))
	nameCall := rec.Stop()
	total := nd.Size.X + countSize.X
	x := r.Min.X + (r.Dx()-total)/2
	y := r.Min.Y + (r.Dy()-nd.Size.Y)/2
	o := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	nameCall.Add(gtx.Ops)
	o.Pop()
	if count != "" {
		// On the name's baseline (Baseline counts up from the bottom).
		base := y + nd.Size.Y - nd.Baseline
		o := op.Offset(image.Pt(x+nd.Size.X+guikit.Dp(gtx, 10), base-(countSize.Y-countBase))).Push(gtx.Ops)
		countCall.Add(gtx.Ops)
		o.Pop()
	}
}

// cards draws the selected app's windows at at, width w.
func (u *UI) cards(gtx layout.Context, g geometry, apps []switcher.App, sel switcher.Selection, pics map[string]image.Image, at image.Point, w int) {
	if sel.App < 0 || sel.App >= len(apps) {
		return
	}
	a := apps[sel.App]
	cw := guikit.Dp(gtx, cardW+2*cardPad)
	gap := guikit.Dp(gtx, cardGap)
	if u.cardsOf != a.ID {
		u.cardsOf, u.cardScroll = a.ID, 0
	}
	x0 := at.X + (w-g.cardsW)/2
	if g.cardsW > w {
		if sel.InWindows {
			c := sel.Window * (cw + gap)
			reveal(&u.cardScroll, c, c+cw, w, g.cardsW)
		}
		x0 = at.X - u.cardScroll
	}
	view := image.Rect(at.X, at.Y, at.X+w, at.Y+g.cardBlockH)
	defer clip.Rect(view).Push(gtx.Ops).Pop()
	pad := guikit.Dp(gtx, cardPad)
	for j, win := range a.Windows {
		r := image.Rect(x0+j*(cw+gap), at.Y, x0+j*(cw+gap)+cw, at.Y+g.cardBlockH)
		if !r.Overlaps(view) {
			continue
		}
		selected := sel.InWindows && j == sel.Window
		if selected {
			u.ring(gtx, r, guikit.Dp(gtx, cardRing))
		}
		u.hits = append(u.hits, hit{r: r.Intersect(view), sel: switcher.Selection{App: sel.App, Window: j, InWindows: true}})
		pr := image.Rect(r.Min.X+pad, r.Min.Y+pad, r.Max.X-pad, r.Min.Y+pad+guikit.Dp(gtx, cardH))
		u.card(gtx, a.ID, win, pics[win.ID], pr)
		st := stTitle
		c := u.pal.Dim
		if selected {
			st, c = stTitleB, u.pal.Text
		}
		lg := gtx
		lg.Constraints = layout.Exact(image.Pt(pr.Dx(), guikit.Dp(gtx, labelH)))
		o := op.Offset(image.Pt(pr.Min.X, pr.Max.Y+guikit.Dp(gtx, labelGap))).Push(gtx.Ops)
		widget.Label{MaxLines: 1, Truncator: "…", Alignment: text.Middle}.Layout(lg, u.th.Shaper, st.Font(), st.Size, win.Title, guikit.Material(gtx, c))
		o.Pop()
	}
}

// card is one window's picture with its workspace, or its app's icon
// when there is no picture yet.
func (u *UI) card(gtx layout.Context, appID string, w switcher.Window, pic image.Image, r image.Rectangle) {
	rad := guikit.Dp(gtx, cardRadius)
	guikit.FillRRect(gtx, r, rad, u.pal.Group)
	st := clip.UniformRRect(r, rad).Push(gtx.Ops)
	if pic != nil {
		u.drawImage(gtx, pic, r, true)
	} else {
		s := guikit.Dp(gtx, 64)
		ic := image.Rect(r.Min.X+(r.Dx()-s)/2, r.Min.Y+(r.Dy()-s)/2, r.Min.X+(r.Dx()-s)/2+s, r.Min.Y+(r.Dy()-s)/2+s)
		u.appIcon(gtx, appID, ic)
	}
	st.Pop()
	guikit.StrokeRRect(gtx, r, rad, 1, u.pal.Divider)
	if badge := workspaceBadge(w); badge != "" {
		bg := gtx
		bg.Constraints = layout.Constraints{Max: image.Pt(r.Dx()-guikit.Dp(gtx, 16), r.Dy())}
		rec := op.Record(gtx.Ops)
		d := layout.Inset{Top: 2, Bottom: 2, Left: 6, Right: 6}.Layout(bg, func(gtx layout.Context) layout.Dimensions {
			return widget.Label{MaxLines: 1, Truncator: "…"}.Layout(gtx, u.th.Shaper, stBadge.Font(), stBadge.Size, badge, guikit.Material(gtx, guikit.ColText2))
		})
		call := rec.Stop()
		at := image.Pt(r.Max.X-guikit.Dp(gtx, 8)-d.Size.X, r.Min.Y+guikit.Dp(gtx, 8))
		// Dark in both palettes: it sits on the window's picture.
		guikit.FillRRect(gtx, image.Rectangle{Min: at, Max: at.Add(d.Size)}, guikit.Dp(gtx, 5), guikit.Alpha(guikit.ColKeyBox, 0.7))
		o := op.Offset(at).Push(gtx.Ops)
		call.Add(gtx.Ops)
		o.Pop()
	}
}

// workspaceBadge is the corner label of a card.
func workspaceBadge(w switcher.Window) string {
	switch {
	case w.Minimized || w.Scratchpad:
		return i18n.T("Hidden")
	case strings.TrimSpace(w.Workspace) != "":
		return i18n.Tf("Workspace %s", w.Workspace)
	}
	return ""
}

// hints is the key line under the cards: Tab app, ↓ or ` windows, ← →
// window, W close, Q quit app.
func (u *UI) hints(gtx layout.Context) layout.Dimensions {
	type part struct {
		key  string
		word string
	}
	groups := [][]part{
		{{key: "Tab"}, {word: i18n.T("app")}},
		{{key: "↓"}, {word: i18n.T("or")}, {key: "`"}, {word: i18n.T("windows")}},
		{{key: "←"}, {key: "→"}, {word: i18n.T("window")}},
		{{key: "W"}, {word: i18n.T("close")}},
		{{key: "Q"}, {word: i18n.T("quit app")}},
	}
	var children []layout.FlexChild
	for gi, grp := range groups {
		if gi > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: 14}.Layout))
		}
		for pi, p := range grp {
			if pi > 0 {
				children = append(children, layout.Rigid(layout.Spacer{Width: 5}.Layout))
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				if p.key != "" {
					return u.keyCap(gtx, p.key)
				}
				return widget.Label{MaxLines: 1}.Layout(gtx, u.th.Shaper, stHint.Font(), stHint.Size, p.word, guikit.Material(gtx, u.pal.Dim))
			}))
		}
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// keyCap draws a key as the mock's kbd: a small raised box.
func (u *UI) keyCap(gtx layout.Context, k string) layout.Dimensions {
	gtx.Constraints.Min = image.Point{}
	m := op.Record(gtx.Ops)
	d := layout.Inset{Top: 2, Bottom: 3, Left: 6, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return widget.Label{MaxLines: 1}.Layout(gtx, u.th.Shaper, stKey.Font(), stKey.Size, k, guikit.Material(gtx, u.pal.Text2))
	})
	call := m.Stop()
	r := image.Rectangle{Max: d.Size}
	rad := guikit.Dp(gtx, 5)
	guikit.FillRRect(gtx, r, rad, u.pal.Divider)
	inner := r.Inset(max(1, guikit.Dp(gtx, 1)))
	guikit.FillRRect(gtx, inner, max(0, rad-1), u.pal.Field)
	call.Add(gtx.Ops)
	return d
}

// handlePointer turns the last frame's pointer events into picks: moving
// over a tile or card selects it, a press and release on one focuses it.
// The pointer that is already over the panel when it appears selects
// nothing until it moves.
func (u *UI) handlePointer(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: u, Kinds: pointer.Enter | pointer.Move | pointer.Press | pointer.Release | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		i := u.hitAt(e.Position)
		switch e.Kind {
		case pointer.Enter:
			u.hovered = i
		case pointer.Move:
			if i != u.hovered {
				u.hovered = i
				if i >= 0 && u.onHover != nil {
					u.onHover(u.hits[i].sel)
				}
			}
		case pointer.Press:
			u.pressed = i
		case pointer.Release:
			if i >= 0 && i == u.pressed && u.onClick != nil {
				u.onClick(u.hits[i].sel)
			}
			u.pressed = -1
		case pointer.Leave, pointer.Cancel:
			u.hovered, u.pressed = -1, -1
		}
	}
}

// hitAt is the index of the tile or card at p, or -1.
func (u *UI) hitAt(p f32.Point) int {
	pt := image.Pt(int(p.X), int(p.Y))
	for i, h := range u.hits {
		if pt.In(h.r) {
			return i
		}
	}
	return -1
}
