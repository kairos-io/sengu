package main

import (
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// The keys the panel takes (the design note's Keys table): Tab and
// Shift+Tab, the arrows, the key above Tab, W, Q, Esc, and the Alt
// release that commits. Alt is held the whole time, so every filter
// accepts any modifier.

// anyMods is every modifier: Alt is down, Shift may be.
const anyMods = key.ModAlt | key.ModShift | key.ModCtrl | key.ModSuper | key.ModCommand

// The key above Tab: its names are aboveTab, in surface_sengugio.go and
// surface_stock.go.

// keyOf maps a Gio key event to the switcher's key; ok is false for a
// key the switcher does not take. Only presses count, and Alt's release.
// A Tab or key-above-Tab press with Alt up stands for the missed Alt
// release.
func keyOf(e key.Event) (switcher.Key, bool) {
	if e.Name == key.NameAlt {
		if e.State == key.Release {
			return switcher.Key{Code: switcher.KeyAlt, Release: true}, true
		}
		return switcher.Key{}, false
	}
	if e.State != key.Press {
		return switcher.Key{}, false
	}
	if !e.Modifiers.Contain(key.ModAlt) && (e.Name == key.NameTab || isAboveTab(e.Name)) {
		// Tab or the key above Tab with Alt up: the Alt release was
		// missed (lost between the keyboard's enter and the first
		// frame, or sent to another window), and this press is the
		// first sign of it. It commits, as the i3 grab does
		// (xKeysOf), so the panel never waits on a release that
		// already happened.
		return switcher.Key{Code: switcher.KeyAlt, Release: true}, true
	}
	switch e.Name {
	case key.NameTab:
		if e.Modifiers.Contain(key.ModShift) {
			return switcher.Key{Code: switcher.KeyShiftTab}, true
		}
		return switcher.Key{Code: switcher.KeyTab}, true
	case key.NameLeftArrow:
		return switcher.Key{Code: switcher.KeyLeft}, true
	case key.NameRightArrow:
		return switcher.Key{Code: switcher.KeyRight}, true
	case key.NameUpArrow:
		return switcher.Key{Code: switcher.KeyUp}, true
	case key.NameDownArrow:
		return switcher.Key{Code: switcher.KeyDown}, true
	case "W":
		return switcher.Key{Code: switcher.KeyW}, true
	case "Q":
		return switcher.Key{Code: switcher.KeyQ}, true
	case key.NameEscape:
		return switcher.Key{Code: switcher.KeyEsc}, true
	}
	if isAboveTab(e.Name) {
		return switcher.Key{Code: switcher.KeyAboveTab}, true
	}
	return switcher.Key{}, false
}

// isAboveTab reports whether n is a name of the key above Tab.
func isAboveTab(n key.Name) bool {
	for _, a := range aboveTab {
		if n == a {
			return true
		}
	}
	return false
}

// keyFilters are the panel's keys, read with any modifier down.
func keyFilters() []event.Filter {
	names := []key.Name{key.NameTab, key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow,
		"W", "Q", key.NameEscape, key.NameAlt}
	names = append(names, aboveTab...)
	fs := make([]event.Filter, 0, len(names))
	for _, n := range names {
		fs = append(fs, key.Filter{Name: n, Optional: anyMods})
	}
	return fs
}

// handleKeys hands the frame's keys to onKey. It runs for the empty frame
// too: the window has the keyboard before the panel shows.
func (u *UI) handleKeys(gtx layout.Context) {
	fs := keyFilters()
	for {
		ev, ok := gtx.Event(fs...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok {
			continue
		}
		if k, ok := keyOf(e); ok && u.onKey != nil {
			u.onKey(k)
		}
	}
}
