package main

import (
	"flag"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/kairos-io/sengu/pkg/guikit"
	"github.com/kairos-io/sengu/pkg/i18n"
	"github.com/kairos-io/sengu/pkg/switcher"
)

// The screenshot tests draw the switcher and compare it with the PNGs in
// testdata/, within a small tolerance: llvmpipe's anti-aliasing moves a
// little between Mesa releases. `go test -tags nox11,novulkan -run
// TestSwitcherScreenshots ./cmd/sengu-switcher/ -update` rewrites them.
// The floating panel is drawn over a stand-in for the desktop, so the
// shadow shows; switcher-opaque.png is the stock build's square window.
//
// They need an EGL with a surfaceless platform (Mesa), and skip without one
// or with SENGU_GUI_SKIP_SCREENSHOTS=1; CI sets
// SENGU_GUI_REQUIRE_SCREENSHOTS=1 so that a runner without Mesa fails. The
// same helpers as cmd/sengu-launcher/screenshot_test.go.
var update = flag.Bool("update", false, "rewrite the golden screenshots in testdata/")

const (
	pixelTol = 24
	pageTol  = 0.004
)

func TestMain(m *testing.M) {
	if os.Getenv("EGL_PLATFORM") == "" {
		os.Setenv("EGL_PLATFORM", "surfaceless")
	}
	os.Exit(m.Run())
}

func needGPU(t *testing.T) {
	t.Helper()
	if os.Getenv("SENGU_GUI_SKIP_SCREENSHOTS") == "1" {
		t.Skip("SENGU_GUI_SKIP_SCREENSHOTS=1")
	}
	probe, err := headless.NewWindow(8, 8)
	if err != nil {
		if os.Getenv("SENGU_GUI_REQUIRE_SCREENSHOTS") == "1" {
			t.Fatalf("no headless GPU context: %v", err)
		}
		t.Skipf("no headless GPU context (EGL with Mesa's surfaceless platform): %v", err)
	}
	probe.Release()
}

// testPicture is a window's picture as the mock draws one: a title bar
// with three dots, lines of text and a coloured block.
func testPicture(dark bool, accent color.NRGBA, seed int) image.Image {
	const w, h = 416, 264
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fill := func(r image.Rectangle, c color.NRGBA) {
		draw.Draw(img, r, &image.Uniform{c}, image.Point{}, draw.Over)
	}
	body := guikit.RGB(0x2a2620)
	if dark {
		body = guikit.RGB(0x14120f)
	}
	fill(img.Bounds(), body)
	fill(image.Rect(0, 0, w, 36), guikit.RGB(0x29261f))
	for k := range 3 {
		fill(image.Rect(16+k*20, 12, 28+k*20, 24), guikit.RGB(0x5d574b))
	}
	text := guikit.RGB(0xefe6d4)
	y := 60
	for k, f := range []float64{0.7, 0.86, 0, 0.6, 0.5} {
		if f == 0 {
			fill(image.Rect(24, y, 24+(w-48)*45/100, y+44), guikit.Alpha(accent, 0.55))
			y += 60
			continue
		}
		f = f - float64((seed+k)%3)*0.08
		fill(image.Rect(24, y, 24+int(float64(w-48)*f), y+12), guikit.Alpha(text, 0.16+0.12*float32((k+seed)%2)))
		y += 28
	}
	return img
}

// mockPictures is a picture for each listed window of apps.
func mockPictures(apps []switcher.App, looks fakeLooks, which func(id string) bool) map[string]image.Image {
	pics := map[string]image.Image{}
	for _, a := range apps {
		for k, w := range a.Windows {
			if which != nil && !which(w.ID) {
				continue
			}
			c := looks.colors[a.ID]
			pics[w.ID] = testPicture(a.ID == "foot" || a.ID == "code", c[1], k)
		}
	}
	return pics
}

// shot draws the harness's UI over the desktop stand-in (floating) or at
// the panel's size (opaque).
func (h *harness) shot(t *testing.T) *image.RGBA {
	t.Helper()
	if !h.u.transparent {
		// The opaque window is the panel's size (fitWindow).
		h.frames(1)
		h.size = h.u.Panel().Size()
	}
	h.frames(1)
	sz := h.size
	win, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer win.Release()
	gtx := h.gtx()
	if h.u.transparent {
		// A warm dark desktop, as the mock-up's, with two windows.
		st := clip.Rect{Max: sz}.Push(gtx.Ops)
		paint.LinearGradientOp{
			Stop1: f32.Pt(float32(sz.X)*0.3, 0), Color1: color.NRGBA{R: 0x3a, G: 0x2a, B: 0x18, A: 0xff},
			Stop2: f32.Pt(float32(sz.X)*0.7, float32(sz.Y)), Color2: color.NRGBA{R: 0x0d, G: 0x0c, B: 0x0a, A: 0xff},
		}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		st.Pop()
		guikit.FillRRect(gtx, image.Rect(30, 20, 430, 300), 12, color.NRGBA{R: 0x1c, G: 0x1a, B: 0x16, A: 0x80})
		guikit.FillRRect(gtx, image.Rect(sz.X-500, 160, sz.X-30, sz.Y-20), 12, color.NRGBA{R: 0x1c, G: 0x1a, B: 0x16, A: 0x66})
	}
	h.u.Layout(gtx, h.apps, h.sel, h.pics)
	h.r.Frame(&h.ops)
	if err := win.Frame(&h.ops); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rectangle{Max: sz})
	if err := win.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	return img
}

func TestSwitcherScreenshots(t *testing.T) {
	needGPU(t)
	mock := func(sel switcher.Selection, which func(string) bool) *harness {
		apps, looks := mockApps()
		h := newHarness(t, apps, looks, sel)
		if which != nil {
			h.pics = mockPictures(apps, looks, which)
		}
		return h
	}
	all := func(string) bool { return true }
	cases := []struct {
		name string
		make func() *harness
	}{
		// Seven apps, Firefox selected, its three windows with pictures.
		{"switcher-previews", func() *harness { return mock(switcher.Selection{App: 1}, all) }},
		// No pictures yet: each card shows the app's icon.
		{"switcher-icon-cards", func() *harness { return mock(switcher.Selection{App: 1}, nil) }},
		// A picture for the windows seen on screen, the icon for the
		// one that was not.
		{"switcher-mixed", func() *harness {
			return mock(switcher.Selection{App: 1}, func(id string) bool { return id != "firefox-c" })
		}},
		// The selection on a window: the card's ring, the tile's tint.
		{"switcher-window-row", func() *harness { return mock(switcher.Selection{App: 1, Window: 1, InWindows: true}, all) }},
		// Twenty apps: 56 dp tiles, the row scrolled to the selection;
		// most have no icon (letter tiles).
		{"switcher-many-apps", func() *harness {
			_, looks := mockApps()
			return newHarness(t, manyApps(20), looks, switcher.Selection{App: 17})
		}},
		{"switcher-day", func() *harness {
			h := mock(switcher.Selection{App: 1}, all)
			h.u.pal = guikit.SenguPalette(false)
			return h
		}},
		// The stock build (i3): square and opaque.
		{"switcher-opaque", func() *harness {
			h := mock(switcher.Selection{App: 1}, all)
			h.u.transparent = false
			return h
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := c.make()
			compare(t, c.name, h.shot(t))
		})
	}
}

// TestI18nScreenshots draws the window row in Italian, which runs longer
// than English: the hints and the counts must hold the longer words.
func TestI18nScreenshots(t *testing.T) {
	needGPU(t)
	if i18n.SetLanguage("it") != "it" {
		t.Fatal("no it catalog")
	}
	t.Cleanup(func() { i18n.SetLanguage() })
	apps, looks := mockApps()
	h := newHarness(t, apps, looks, switcher.Selection{App: 1, Window: 1, InWindows: true})
	h.pics = mockPictures(apps, looks, func(id string) bool { return id != "firefox-c" })
	compare(t, "i18n-it-switcher", h.shot(t))
}

func compare(t *testing.T, name string, got *image.RGBA) {
	t.Helper()
	path := filepath.Join("testdata", name+".png")
	if *update {
		if err := writePNG(path, got); err != nil {
			t.Fatal(err)
		}
		return
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("%v (run go test -update to make it)", err)
	}
	defer f.Close()
	want, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if want.Bounds() != got.Bounds() {
		t.Fatalf("size %v, golden %v", got.Bounds(), want.Bounds())
	}
	diff := 0
	b := got.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r1, g1, b1, _ := got.At(x, y).RGBA()
			r2, g2, b2, _ := want.At(x, y).RGBA()
			if far(r1, r2) || far(g1, g2) || far(b1, b2) {
				diff++
			}
		}
	}
	if frac := float64(diff) / float64(b.Dx()*b.Dy()); frac > pageTol {
		out := filepath.Join(t.TempDir(), name+".png")
		_ = writePNG(out, got)
		t.Errorf("%.2f%% of the pixels differ from %s (limit %.2f%%); this run's image: %s", frac*100, path, pageTol*100, out)
	}
}

func far(a, b uint32) bool {
	a, b = a>>8, b>>8
	if a > b {
		return a-b > pixelTol
	}
	return b-a > pixelTol
}

func writePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
