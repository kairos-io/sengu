package switcher

import (
	"context"
	"image"
	"math"
	"path/filepath"
	"time"
)

// Window pictures on sway, niri and i3. None of them can picture a window
// that is not on screen (sway 1.10 and niri 26.04 have no per-window
// capture, i3 has no compositor), so a picture is the output's pixels
// cropped to the window's rectangle, taken only for windows on screen now.
// Pictures live in memory only: the shared buffer is a memfd, and nothing
// is written to disk.

// Frame is the pixels of one output, 4 bytes a pixel, rows Stride bytes
// apart, at the output's scale.
type Frame struct {
	Width, Height, Stride int
	Pix                   []byte
	// BGR: the bytes are B, G, R, X (XRGB8888 in memory, as wl_shm and an
	// X server's ZPixmap give it); otherwise R, G, B, X.
	BGR bool
	// YInvert: the rows run bottom to top.
	YInvert bool
}

// Output is one output: its name and its place in the desktop's layout, in
// logical pixels.
type Output struct {
	Name string
	Rect image.Rectangle
}

// ScreenGrab takes the pixels of outputs and hands each one it got to use.
// use must not keep the Frame: its pixels may be unmapped when use returns.
// An output it cannot take is skipped. The Wayland grab finds an output by
// its name; the X11 one reads its place on the root window.
type ScreenGrab func(ctx context.Context, outputs []Output, use func(output string, f *Frame)) error

// WithScreenGrab gives a sway, i3 or niri backend the way to take the
// screen's pixels (on i3 the daemon's X11 grab) and returns it. Other
// backends are returned as they are.
func WithScreenGrab(b Backend, g ScreenGrab) Backend {
	switch b := b.(type) {
	case *i3Backend:
		b.grab = g
	case *niriBackend:
		b.grab = g
	}
	return b
}

// WaylandSocket is the compositor's socket path: WAYLAND_DISPLAY (default
// wayland-0), under XDG_RUNTIME_DIR unless absolute.
func WaylandSocket(getenv func(string) string) string {
	d := getenv("WAYLAND_DISPLAY")
	if d == "" {
		d = "wayland-0"
	}
	if filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(getenv("XDG_RUNTIME_DIR"), d)
}

// shot is one window to picture: its rectangle in the output's logical
// coordinates.
type shot struct {
	id     string
	output string
	rect   image.Rectangle
}

// captureShots grabs the outputs the shots are on and sends one picture per
// shot, cropped and scaled to at most maxW pixels wide. places are the
// outputs' logical rectangles: the frame's size over theirs is the scale.
func captureShots(ctx context.Context, grab ScreenGrab, shots []shot, places map[string]image.Rectangle, maxW int, out chan<- Picture) {
	byOutput := map[string][]shot{}
	var outputs []Output
	for _, s := range shots {
		place, ok := places[s.output]
		if !ok {
			continue
		}
		if len(byOutput[s.output]) == 0 {
			outputs = append(outputs, Output{Name: s.output, Rect: place})
		}
		byOutput[s.output] = append(byOutput[s.output], s)
	}
	if len(outputs) == 0 {
		return
	}
	var pics []Picture
	_ = grab(ctx, outputs, func(name string, f *Frame) {
		at := time.Now()
		size := places[name].Size()
		if size.X <= 0 || size.Y <= 0 || f.Width <= 0 || f.Height <= 0 {
			return
		}
		sx := float64(f.Width) / float64(size.X)
		sy := float64(f.Height) / float64(size.Y)
		if math.Abs(sx-sy) > 0.05*sx {
			// A rotated output: the buffer is not in layout
			// orientation. No pictures rather than wrong ones.
			return
		}
		for _, s := range byOutput[name] {
			// Only a window wholly on its output: a strip of a
			// half-visible one (a niri column scrolled half out)
			// is no picture of it, and would replace a whole
			// snapshot taken earlier.
			r := s.rect
			if r.Empty() || !r.In(image.Rectangle{Max: size}) {
				continue
			}
			px := image.Rect(
				int(math.Floor(float64(r.Min.X)*sx)), int(math.Floor(float64(r.Min.Y)*sy)),
				int(math.Ceil(float64(r.Max.X)*sx)), int(math.Ceil(float64(r.Max.Y)*sy)),
			).Intersect(image.Rect(0, 0, f.Width, f.Height))
			if px.Dx() < 2 || px.Dy() < 2 {
				continue
			}
			pics = append(pics, Picture{WindowID: s.id, Img: cropScale(f, px, maxW), At: at})
		}
	})
	for _, p := range pics {
		select {
		case out <- p:
		case <-ctx.Done():
			return
		}
	}
}

// cropScale is the region r of f (in buffer pixels) scaled down to at most
// maxW pixels wide, keeping its shape; never scaled up. Each picture pixel
// is the mean of the frame pixels under it.
func cropScale(f *Frame, r image.Rectangle, maxW int) *image.RGBA {
	dw := r.Dx()
	if maxW > 0 && dw > maxW {
		dw = maxW
	}
	dh := int(math.Round(float64(r.Dy()) * float64(dw) / float64(r.Dx())))
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	ri, bi := 0, 2
	if f.BGR {
		ri, bi = 2, 0
	}
	// The frame columns under each picture column.
	x0 := make([]int, dw+1)
	for x := range x0 {
		x0[x] = r.Min.X + x*r.Dx()/dw
	}
	sums := make([]uint32, 3*dw)
	for y := 0; y < dh; y++ {
		ya, yb := r.Min.Y+y*r.Dy()/dh, r.Min.Y+(y+1)*r.Dy()/dh
		if yb <= ya {
			yb = ya + 1
		}
		clear(sums)
		for sy := ya; sy < yb; sy++ {
			row := sy
			if f.YInvert {
				row = f.Height - 1 - sy
			}
			src := f.Pix[row*f.Stride:]
			for x := 0; x < dw; x++ {
				var r, g, b uint32
				xb := x0[x+1]
				if xb <= x0[x] {
					xb = x0[x] + 1
				}
				for sx := x0[x]; sx < xb; sx++ {
					p := src[4*sx : 4*sx+4]
					r += uint32(p[ri])
					g += uint32(p[1])
					b += uint32(p[bi])
				}
				sums[3*x] += r
				sums[3*x+1] += g
				sums[3*x+2] += b
			}
		}
		drow := dst.Pix[y*dst.Stride:]
		for x := 0; x < dw; x++ {
			xb := x0[x+1]
			if xb <= x0[x] {
				xb = x0[x] + 1
			}
			n := uint32((xb - x0[x]) * (yb - ya))
			drow[4*x] = uint8(sums[3*x] / n)
			drow[4*x+1] = uint8(sums[3*x+1] / n)
			drow[4*x+2] = uint8(sums[3*x+2] / n)
			drow[4*x+3] = 0xff
		}
	}
	return dst
}

// wanted is ids as a set.
func wanted(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}
