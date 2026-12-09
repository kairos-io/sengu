//go:build !nox11

package main

// The i3 build's window pictures: i3 has no compositor and no capture
// protocol, so a picture is the root window's pixels (XGetImage) under
// each output, cropped to the window by pkg/switcher. Each grab opens a
// connection of its own, so it never shares one with the keyboard grab or
// Gio. The pixels stay in this process's memory.

/*
#cgo pkg-config: x11
#include <stdlib.h>
#include <pthread.h>
#include <X11/Xlib.h>
#include <X11/Xutil.h>

// Xlib's default error handler exits the process. A grab's errors (an
// output gone between the tree read and the grab) must only lose the
// picture, so the grab's displays get a handler that notes the error;
// every other display's errors go to the handler that was there before.
static XErrorHandler sengu_prev_handler;
static Display *volatile sengu_shot_dpy;
static volatile int sengu_shot_err;
static pthread_once_t sengu_shot_once = PTHREAD_ONCE_INIT;

static int sengu_shot_handler(Display *d, XErrorEvent *e) {
	if (d == sengu_shot_dpy) {
		sengu_shot_err = 1;
		return 0;
	}
	if (sengu_prev_handler != NULL)
		return sengu_prev_handler(d, e);
	return 0;
}

static void sengu_shot_install(void) {
	sengu_prev_handler = XSetErrorHandler(sengu_shot_handler);
}

static Display *sengu_shot_open(void) {
	Display *d;

	XInitThreads();
	pthread_once(&sengu_shot_once, sengu_shot_install);
	d = XOpenDisplay(NULL);
	sengu_shot_dpy = d;
	return d;
}

static void sengu_shot_close(Display *d) {
	sengu_shot_dpy = NULL;
	XCloseDisplay(d);
}

// sengu_shot_get is the root's pixels in the rectangle, clipped to the
// screen, or NULL.
static XImage *sengu_shot_get(Display *d, int x, int y, int w, int h) {
	int sw = DisplayWidth(d, DefaultScreen(d)), sh = DisplayHeight(d, DefaultScreen(d));
	XImage *img;

	if (x < 0) { w += x; x = 0; }
	if (y < 0) { h += y; y = 0; }
	if (x + w > sw) w = sw - x;
	if (y + h > sh) h = sh - y;
	if (w <= 0 || h <= 0)
		return NULL;
	sengu_shot_err = 0;
	img = XGetImage(d, DefaultRootWindow(d), x, y, (unsigned)w, (unsigned)h, AllPlanes, ZPixmap);
	XSync(d, False);
	if (sengu_shot_err && img != NULL) {
		XDestroyImage(img);
		return NULL;
	}
	return img;
}

static void sengu_shot_free(XImage *img) { XDestroyImage(img); }
*/
import "C"

import (
	"context"
	"errors"
	"sync"
	"unsafe"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// x11ShotMu: one grab at a time (the error handler watches one display).
var x11ShotMu sync.Mutex

// x11ScreenGrab is i3's screen grab, or nil outside an X11 session (sway
// and niri have their Wayland grab from switcher.Detect).
func x11ScreenGrab(getenv func(string) string) switcher.ScreenGrab {
	if getenv("DISPLAY") == "" || getenv("WAYLAND_DISPLAY") != "" || getenv("I3SOCK") == "" || getenv("SWAYSOCK") != "" {
		return nil
	}
	return grabX11
}

func grabX11(ctx context.Context, outputs []switcher.Output, use func(string, *switcher.Frame)) error {
	x11ShotMu.Lock()
	defer x11ShotMu.Unlock()
	d := C.sengu_shot_open()
	if d == nil {
		return errors.New("cannot connect to the X server")
	}
	defer C.sengu_shot_close(d)
	for _, o := range outputs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r := o.Rect
		img := C.sengu_shot_get(d, C.int(r.Min.X), C.int(r.Min.Y), C.int(r.Dx()), C.int(r.Dy()))
		if img == nil {
			continue
		}
		f, ok := x11Frame(img)
		if ok && f.Width == r.Dx() && f.Height == r.Dy() {
			use(o.Name, f)
		}
		C.sengu_shot_free(img)
	}
	return nil
}

// x11Frame reads a 32-bit ZPixmap with 8-bit channels, the depth-24 and
// depth-32 TrueColor visuals every current X server gives.
func x11Frame(img *C.XImage) (*switcher.Frame, bool) {
	if img.bits_per_pixel != 32 || img.byte_order != C.LSBFirst || img.data == nil {
		return nil, false
	}
	var bgr bool
	switch {
	case img.red_mask == 0xff0000 && img.green_mask == 0xff00 && img.blue_mask == 0xff:
		bgr = true
	case img.red_mask == 0xff && img.green_mask == 0xff00 && img.blue_mask == 0xff0000:
	default:
		return nil, false
	}
	w, h, stride := int(img.width), int(img.height), int(img.bytes_per_line)
	return &switcher.Frame{
		Width: w, Height: h, Stride: stride,
		Pix: unsafe.Slice((*byte)(unsafe.Pointer(img.data)), stride*h),
		BGR: bgr,
	}, true
}
