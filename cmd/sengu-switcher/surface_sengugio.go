//go:build sengugio

package main

import (
	"image"

	"gioui.org/app"
	"gioui.org/io/key"
	"gioui.org/unit"
)

// The sengugio build links Gio patched with
// patches/gio/0001-sengu-transparent-window.patch to 0004 (applied in the
// Docker stages of the Wayland desktops, as for the launcher). Its window
// is transparent, so the panel is drawn rounded with a shadow, and only
// the panel takes input. 0004 sends the window an Alt release when Alt was
// let go before it got the keyboard, which the panel takes as any Alt
// release (keys.go), and names the key above Tab "`" on every layout.

// transparent reports whether the window is transparent, so the panel is
// drawn rounded and shadowed over the desktop instead of square.
const transparent = true

// surfaceOptions are the window options of the transparent surface.
func surfaceOptions() []app.Option {
	return []app.Option{app.Transparent()}
}

// setInputRegion limits the window's input to r, the panel, in window
// pixels, so a click beside the panel reaches the window below.
func setInputRegion(w *app.Window, r image.Rectangle) {
	w.SetInputRegion(r)
}

// persistentWindow says one window is kept for the session, made before
// the first Alt+Tab (prewarm), and mapped empty at once when a session
// begins so that it has the keyboard for the Alt release.
const persistentWindow = true

// aboveTab is the name of the key above Tab: patch 0004 names that key
// (keycode 49) "`" on every layout, so the panel matches it by its
// hardware code.
var aboveTab = []key.Name{"`"}

// canHide reports whether w can be unmapped and mapped again instead of
// closed: the patched Wayland driver can, once it exists.
func canHide(w *app.Window) bool { return w.CanSetVisible() }

// setVisible unmaps (false) or maps again (true) the window.
func setVisible(w *app.Window, visible bool) { w.SetVisible(visible) }

// fitWindow does nothing: the transparent window keeps its size, and the
// panel inside it is already as tall as its content. It asks for no
// resize, so it returns the zero size.
func fitWindow(w *app.Window, m unit.Metric, size image.Point, last *image.Point) image.Point {
	return image.Point{}
}

// centreWindow does nothing: the compositor centres the window geometry.
func centreWindow() {}
