//go:build !nox11

package main

import (
	"context"
	"image"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// The X11 grab reads the root's pixels under an output: on an X server
// (Xvfb) with a green window at the top left, a 200×100 output at (50,20)
// gives a 200×100 green frame. (Xvfb does not draw a root background set
// with xsetroot, so the colour comes from an xterm.)
func TestX11ScreenGrabReadsTheRoot(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("no X server (run under xvfb-run)")
	}
	xterm := exec.Command("xterm", "-bg", "#00ff00", "-fg", "#00ff00", "-geometry", "80x24+0+0")
	if err := xterm.Start(); err != nil {
		t.Skipf("xterm: %v", err)
	}
	t.Cleanup(func() { _ = xterm.Process.Kill(); _ = xterm.Wait() })
	var got *switcher.Frame
	var r, g, b byte
	deadline := time.Now().Add(5 * time.Second)
	for {
		got = nil
		err := grabX11(context.Background(), []switcher.Output{{Name: "X", Rect: image.Rect(50, 20, 250, 120)}}, func(name string, f *switcher.Frame) {
			got = &switcher.Frame{Width: f.Width, Height: f.Height, Stride: f.Stride, BGR: f.BGR}
			p := f.Pix[f.Stride*50+4*100:]
			r, g, b = p[0], p[1], p[2]
			if f.BGR {
				r, b = b, r
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if got == nil || got.Width != 200 || got.Height != 100 {
			t.Fatalf("frame %+v, want 200×100", got)
		}
		if r == 0 && g == 0xff && b == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pixel %d,%d,%d, want green", r, g, b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Outside an X11 i3 session there is no X11 grab.
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if x11ScreenGrab(env(map[string]string{"DISPLAY": ":0", "SWAYSOCK": "/s", "I3SOCK": "/s", "WAYLAND_DISPLAY": "wayland-1"})) != nil {
		t.Error("sway got the X11 grab")
	}
	if x11ScreenGrab(env(map[string]string{"DISPLAY": ":0", "I3SOCK": "/s"})) == nil {
		t.Error("i3 has no X11 grab")
	}
}
