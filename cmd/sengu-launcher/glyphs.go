package main

import (
	"hash/fnv"
	"image"
	"image/color"
	"math"
	"strings"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/kairos-io/sengu/pkg/guikit"
	"github.com/kairos-io/sengu/pkg/launcher"
)

// The launcher's own line glyphs, drawn rather than read from the icon
// theme, so they follow the tile and look the same in the screenshot tests:
// the switches, the pills and the actions. Settings use guikit's icons.

type glyph int

const (
	glyphNone glyph = iota
	glyphWifi
	glyphBluetooth
	glyphDND
	glyphMoon
	glyphVolume
	glyphSun
	glyphScissors
	glyphArea
	glyphClipboard
	glyphEmoji
	glyphLock
	glyphPower
	glyphLogout
	glyphRestart
	glyphKeyboard
	glyphDownload
	glyphPerson
	glyphGrid
)

// tileColors are the icon tiles' gradients (the mock-up's g1..g8): warm
// orange, blue, green, violet, amber, graphite, rose, teal.
var tileColors = [8][2]color.NRGBA{
	{guikit.RGB(0xff8a4c), guikit.RGB(0xd14d1a)},
	{guikit.RGB(0x6aa9ff), guikit.RGB(0x2f5fd0)},
	{guikit.RGB(0x59d49f), guikit.RGB(0x1f8c63)},
	{guikit.RGB(0xc58cff), guikit.RGB(0x7a3fd0)},
	{guikit.RGB(0xe7b56d), guikit.RGB(0x9c6b25)},
	{guikit.RGB(0x4a463c), guikit.RGB(0x2c2922)},
	{guikit.RGB(0xff6f8f), guikit.RGB(0xc92f55)},
	{guikit.RGB(0x7fd6e0), guikit.RGB(0x2f97a6)},
}

const (
	tileOrange = iota
	tileBlue
	tileGreen
	tileViolet
	tileAmber
	tileGraphite
	tileRose
	tileTeal
)

// tileInk is the glyph colour on tile t: dark on the amber, as in the
// mock-up, white elsewhere.
func tileInk(t int) color.NRGBA {
	if t == tileAmber {
		return guikit.RGB(0x1a1307)
	}
	return guikit.RGB(0xffffff)
}

// pen strokes in a 16x16 box scaled by k.
type pen struct {
	ops *op.Ops
	k   float32
	c   color.NRGBA
	w   float32
}

func (p pen) pt(x, y float32) f32.Point { return f32.Pt(x*p.k, y*p.k) }

func (p pen) lines(closed bool, pts ...float32) {
	var pa clip.Path
	pa.Begin(p.ops)
	pa.MoveTo(p.pt(pts[0], pts[1]))
	for i := 2; i+1 < len(pts); i += 2 {
		pa.LineTo(p.pt(pts[i], pts[i+1]))
	}
	if closed {
		pa.Close()
	}
	paint.FillShape(p.ops, p.c, clip.Stroke{Path: pa.End(), Width: p.w * p.k}.Op())
}

func (p pen) fill(pts ...float32) {
	var pa clip.Path
	pa.Begin(p.ops)
	pa.MoveTo(p.pt(pts[0], pts[1]))
	for i := 2; i+1 < len(pts); i += 2 {
		pa.LineTo(p.pt(pts[i], pts[i+1]))
	}
	pa.Close()
	paint.FillShape(p.ops, p.c, clip.Outline{Path: pa.End()}.Op())
}

// arc strokes the arc of the circle at (cx, cy) of radius r from angle a0
// (radians, 0 at the right, clockwise on screen) through sweep.
func (p pen) arc(cx, cy, r, a0, sweep float32) {
	var pa clip.Path
	pa.Begin(p.ops)
	c := p.pt(cx, cy)
	pa.MoveTo(p.pt(cx+r*cos(a0), cy+r*sin(a0)))
	pa.ArcTo(c, c, sweep)
	paint.FillShape(p.ops, p.c, clip.Stroke{Path: pa.End(), Width: p.w * p.k}.Op())
}

func (p pen) circle(cx, cy, r float32) { p.arc(cx, cy, r, 0, 2*math.Pi) }

func (p pen) dot(cx, cy, r float32) {
	b := image.Rect(int((cx-r)*p.k+0.5), int((cy-r)*p.k+0.5), int((cx+r)*p.k+0.5), int((cy+r)*p.k+0.5))
	paint.FillShape(p.ops, p.c, clip.Ellipse(b).Op(p.ops))
}

func (p pen) rrect(x0, y0, x1, y1, r float32) {
	b := image.Rect(int(x0*p.k+0.5), int(y0*p.k+0.5), int(x1*p.k+0.5), int(y1*p.k+0.5))
	guikit.StrokeRRect(layout.Context{Ops: p.ops}, b.Inset(-int(p.w*p.k/2)), int(r*p.k+0.5), p.w*p.k, p.c)
}

func cos(a float32) float32 { return float32(math.Cos(float64(a))) }
func sin(a float32) float32 { return float32(math.Sin(float64(a))) }

// drawGlyph draws g in a square of px pixels, at the current offset.
func drawGlyph(ops *op.Ops, g glyph, px float32, c color.NRGBA) {
	p := pen{ops: ops, k: px / 16, c: c, w: 1.6}
	const pi = math.Pi
	switch g {
	case glyphWifi:
		p.arc(8, 13.5, 10, -pi*3/4, pi/2)
		p.arc(8, 13.5, 6.6, -pi*3/4, pi/2)
		p.arc(8, 13.5, 3.3, -pi*3/4, pi/2)
		p.dot(8, 13.2, 1.3)
	case glyphBluetooth:
		p.lines(false, 4, 5, 11.5, 11, 8, 14.2, 8, 1.8, 11.5, 5, 4, 11)
	case glyphDND:
		p.circle(8, 8, 6)
		p.lines(false, 5, 8, 11, 8)
	case glyphMoon:
		moon(p)
	case glyphVolume:
		p.fill(2.5, 6, 5.5, 6, 9, 2.8, 9, 13.2, 5.5, 10, 2.5, 10)
		p.arc(9, 8, 3, -pi/4, pi/2)
		p.arc(9, 8, 5.6, -pi/4, pi/2)
	case glyphSun:
		p.circle(8, 8, 3)
		for i := 0; i < 8; i++ {
			a := float32(i) * pi / 4
			p.lines(false, 8+5.2*cos(a), 8+5.2*sin(a), 8+6.8*cos(a), 8+6.8*sin(a))
		}
	case glyphScissors:
		p.circle(4.5, 11.5, 2.2)
		p.circle(11.5, 11.5, 2.2)
		p.lines(false, 6, 9.8, 11.5, 2.5)
		p.lines(false, 10, 9.8, 4.5, 2.5)
	case glyphArea:
		for _, c := range [][6]float32{{2, 6, 2, 2, 6, 2}, {10, 2, 14, 2, 14, 6}, {14, 10, 14, 14, 10, 14}, {6, 14, 2, 14, 2, 10}} {
			p.lines(false, c[:]...)
		}
	case glyphClipboard:
		p.rrect(3.5, 3, 12.5, 14.5, 1.6)
		p.fill(6, 1.5, 10, 1.5, 10, 4.5, 6, 4.5)
	case glyphEmoji:
		p.circle(8, 8, 6.2)
		p.dot(5.9, 6.5, 1)
		p.dot(10.1, 6.5, 1)
		p.arc(8, 8, 3.4, pi*0.2, pi*0.6)
	case glyphLock:
		p.rrect(3.5, 7.5, 12.5, 14.5, 1.5)
		p.arc(8, 7.5, 3, pi, pi)
	case glyphPower:
		p.arc(8, 8.8, 5.6, -pi/2+0.6, 2*pi-1.2)
		p.lines(false, 8, 1.6, 8, 8)
	case glyphLogout:
		p.lines(false, 9, 2.5, 3, 2.5, 3, 13.5, 9, 13.5)
		p.lines(false, 6.5, 8, 14, 8)
		p.lines(false, 11, 5, 14, 8, 11, 11)
	case glyphRestart:
		p.arc(8, 8.5, 5.5, -pi/2+0.5, 2*pi-1.0)
		p.fill(8.4, 0.6, 11.6, 3.2, 8.4, 5.8)
	case glyphKeyboard:
		p.rrect(1.5, 4, 14.5, 12, 1.5)
		for _, x := range []float32{4.5, 7, 9.5, 12} {
			p.dot(x, 6.8, 0.75)
		}
		p.lines(false, 5, 9.4, 11, 9.4)
	case glyphDownload:
		p.lines(false, 8, 2, 8, 10.5)
		p.lines(false, 4.5, 7, 8, 10.5, 11.5, 7)
		p.lines(false, 3, 13.5, 13, 13.5)
	case glyphPerson:
		p.dot(8, 3.2, 1.6)
		p.lines(false, 3, 6.5, 13, 6.5)
		p.lines(false, 8, 6.5, 8, 10)
		p.lines(false, 5, 14.5, 8, 10, 11, 14.5)
	case glyphGrid:
		for _, c := range [][2]float32{{2.5, 2.5}, {9, 2.5}, {2.5, 9}, {9, 9}} {
			p.rrect(c[0], c[1], c[0]+4.5, c[1]+4.5, 1.2)
		}
	}
}

// moon fills a crescent: the circle at (8, 8) r 6 less the circle at
// (11, 5.5) r 5.
func moon(p pen) {
	const cx, cy, r = 8.0, 8.0, 6.0
	const dx, dy, r2 = 11.0, 5.5, 5.0
	// The two circles meet at angles a1 and a2 of the first.
	d := float32(math.Hypot(dx-cx, dy-cy))
	base := float32(math.Atan2(dy-cy, dx-cx))
	h := float32(math.Acos(float64((r*r + d*d - r2*r2) / (2 * r * d))))
	a1, a2 := base+h, base-h+2*math.Pi
	// The same points seen from the second circle's centre.
	pa1 := f32.Pt(cx+r*cos(a1), cy+r*sin(a1))
	pa2 := f32.Pt(cx+r*cos(a2), cy+r*sin(a2))
	b1 := float32(math.Atan2(float64(pa2.Y-dy), float64(pa2.X-dx)))
	b2 := float32(math.Atan2(float64(pa1.Y-dy), float64(pa1.X-dx)))
	sweep2 := b2 - b1
	for sweep2 > 0 {
		sweep2 -= 2 * math.Pi
	}
	var path clip.Path
	path.Begin(p.ops)
	path.MoveTo(p.pt(pa1.X, pa1.Y))
	c := p.pt(cx, cy)
	path.ArcTo(c, c, a2-a1)
	c2 := p.pt(dx, dy)
	path.ArcTo(c2, c2, sweep2)
	path.Close()
	paint.FillShape(p.ops, p.c, clip.Outline{Path: path.End()}.Op())
}

// iconFor is how a row's tile looks: a glyph or a guikit icon on a
// gradient, or (glyphNone and no icon) the title's first letter.
type tileLook struct {
	glyph glyph
	icon  guikit.IconName
	mark  bool // the Sengu mark
	color int
}

var settingIcons = map[string]guikit.IconName{
	"network": guikit.IconNetwork, "bluetooth": guikit.IconBluetooth, "printers": guikit.IconPrinters,
	"users": guikit.IconUsers, "disks": guikit.IconDisks, "backup": guikit.IconBackup,
	"updates": guikit.IconUpdates, "look": guikit.IconDesktop, "apps": guikit.IconApps,
	"security": guikit.IconSecurity, "extensions": guikit.IconExtensions, "compatibility": guikit.IconCompat,
	"desktop": guikit.IconDesktop, "shortcuts": guikit.IconDesktop, "about": guikit.IconAbout,
}

var actionLooks = map[string]tileLook{
	"Capture/whole":  {glyph: glyphScissors, color: tileRose},
	"Capture/area":   {glyph: glyphArea, color: tileRose},
	"Power/lock":     {glyph: glyphLock, color: tileGraphite},
	"Power/logout":   {glyph: glyphLogout, color: tileGraphite},
	"Power/suspend":  {glyph: glyphMoon, color: tileGraphite},
	"Power/restart":  {glyph: glyphRestart, color: tileGraphite},
	"Power/poweroff": {glyph: glyphPower, color: tileRose},
	"Emoji":          {glyph: glyphEmoji, color: tileAmber},
	"Clipboard":      {glyph: glyphClipboard, color: tileTeal},
	"Help":           {glyph: glyphKeyboard, color: tileAmber},
	"Welcome":        {mark: true, color: tileGraphite},
	"Install apps":   {icon: guikit.IconApps, color: tileViolet},
	"Extensions":     {icon: guikit.IconExtensions, color: tileViolet},
	"Backup":         {icon: guikit.IconBackup, color: tileGreen},
	"Recovery key":   {icon: guikit.IconSecurity, color: tileGreen},
	"Night light":    {glyph: glyphMoon, color: tileAmber},
	"Screen reader":  {glyph: glyphPerson, color: tileTeal},
	"Install Sengu":  {glyph: glyphDownload, color: tileAmber},
	"Update":         {icon: guikit.IconUpdates, color: tileAmber},
	"update":         {icon: guikit.IconUpdates, color: tileAmber},
}

var toggleLooks = map[string]tileLook{
	"wifi":      {glyph: glyphWifi, color: tileBlue},
	"bluetooth": {glyph: glyphBluetooth, color: tileBlue},
	"dnd":       {glyph: glyphDND, color: tileViolet},
	"dark":      {glyph: glyphMoon, color: tileGraphite},
}

// lookOf is the tile of r when it has no icon of its own.
func lookOf(r launcher.Result) tileLook {
	switch r.Kind {
	case launcher.KindSetting:
		page := strings.TrimPrefix(r.ID, "setting:")
		if ic, ok := settingIcons[page]; ok {
			return tileLook{icon: ic, color: tileAmber}
		}
		return tileLook{glyph: glyphGrid, color: tileAmber}
	case launcher.KindToggle:
		if l, ok := toggleLooks[strings.TrimPrefix(r.ID, "toggle:")]; ok {
			return l
		}
	case launcher.KindAction:
		name := strings.TrimPrefix(r.ID, "action:")
		if l, ok := actionLooks[name]; ok {
			return l
		}
		if i := strings.IndexByte(name, '#'); i < 0 {
			return tileLook{glyph: glyphGrid, color: tileGraphite}
		}
	}
	return tileLook{color: hashColor(r.Title)}
}

// hashColor is a steady tile colour for a name.
func hashColor(s string) int {
	h := fnv.New32a()
	h.Write([]byte(s))
	return int(h.Sum32() % uint32(len(tileColors)))
}

// gradientTile fills r (radius rad) with tile colour t, light at the top
// left, as the mock-up's 145° gradients.
func gradientTile(ops *op.Ops, r image.Rectangle, rad int, t int) {
	defer clip.UniformRRect(r, rad).Push(ops).Pop()
	paint.LinearGradientOp{
		Stop1: f32.Pt(float32(r.Min.X), float32(r.Min.Y)), Color1: tileColors[t][0],
		Stop2: f32.Pt(float32(r.Max.X), float32(r.Max.Y)), Color2: tileColors[t][1],
	}.Add(ops)
	paint.PaintOp{}.Add(ops)
}
