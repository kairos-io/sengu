//go:build !sengugio

package main

import (
	"context"
	"fmt"
	"image"
	"os"
	"sync"

	"gioui.org/app"
	"gioui.org/io/key"
	"gioui.org/unit"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// The stock build links upstream Gio (go.mod): CI, the tests and goldens,
// and the X11 build for i3. Its window is opaque, so the panel is square
// with a 1 dp border and fills the window.

// transparent reports whether the window is transparent, so the panel is
// drawn rounded and shadowed over the desktop instead of square.
const transparent = false

// surfaceOptions are the window options of the opaque surface: none.
func surfaceOptions() []app.Option {
	return nil
}

// setInputRegion does nothing: stock Gio has no input region, and an
// opaque window that is all panel takes input everywhere.
func setInputRegion(w *app.Window, r image.Rectangle) {}

// persistentWindow says one window is kept for the session, made before
// the first Alt+Tab, and mapped empty at once when a session begins.
// Stock Gio can neither unmap a window nor draw a clear one, so the window
// is made when the panel's first frame is due and closed at the end.
const persistentWindow = false

// aboveTab are the names stock Gio gives the key above Tab on the shipped
// layouts: ` (us and most others), \ (it), and their shifted symbols.
// Stock Gio names a key by its symbol, not its hardware code, and gives no
// name to a symbol outside ASCII (es: º). On i3 the daemon's keyboard grab
// (x11grab.go) reads the keycode instead; these names are for the window,
// when the grab could not be taken.
var aboveTab = []key.Name{"`", "~", "\\", "|"}

// canHide reports whether w can be unmapped instead of closed: never with
// stock Gio.
func canHide(w *app.Window) bool { return false }

// setVisible does nothing: stock Gio cannot unmap a window.
func setVisible(w *app.Window, visible bool) {}

// fitWindow makes the opaque window the panel's size (in pixels): the
// panel's width follows the number of apps. It sets the size and both
// limits, which the window manager reads as one fixed size; only when the
// size changed. On i3 it then places the window: i3 centres a floating
// window only when it maps, at the size it has then (windowW x windowH),
// and keeps its top-left corner on a resize, so a panel fitted to its
// content sat off to one side.
func fitWindow(w *app.Window, m unit.Metric, size image.Point, last *image.Point) {
	if size.X <= 0 || size.Y <= 0 || size == *last {
		return
	}
	*last = size
	sz := func(px int) unit.Dp { return unit.Dp(m.PxToDp(px)) }
	w.Option(app.Size(sz(size.X), sz(size.Y)), app.MinSize(sz(size.X), sz(size.Y)), app.MaxSize(sz(size.X), sz(size.Y)))
	placeWindow(size)
}

// placer is the one running placement: a newer fit cancels it.
var placer struct {
	sync.Mutex
	cancel context.CancelFunc
}

// placeWindow tells i3 to size the window and centre it on its output in
// one command list, then keeps watching it until it stands centred, as
// Gio's own resize request can reach i3 after that list and put the
// window back at its old corner (switcher.PlaceWindow). One placement runs
// at a time: a newer fit cancels the older. It does nothing outside an i3
// session (on sway the compositor centres).
func placeWindow(size image.Point) {
	sock := i3Socket(os.Getenv)
	if sock == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	placer.Lock()
	if placer.cancel != nil {
		placer.cancel()
	}
	placer.cancel = cancel
	placer.Unlock()
	go func() {
		defer cancel()
		if err := switcher.PlaceWindow(ctx, sock, appID, size.X, size.Y); err != nil {
			fmt.Fprintf(os.Stderr, "sengu-switcher: placing the window: %v\n", err)
		}
	}()
}

// i3Socket is i3's IPC socket, or "" outside an i3 session.
func i3Socket(getenv func(string) string) string {
	if getenv("WAYLAND_DISPLAY") != "" || getenv("SWAYSOCK") != "" {
		return ""
	}
	return getenv("I3SOCK")
}
