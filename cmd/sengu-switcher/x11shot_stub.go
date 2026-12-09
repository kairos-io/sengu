//go:build nox11

package main

import "github.com/kairos-io/sengu/pkg/switcher"

// x11ScreenGrab: the build without X11 (sway, COSMIC, niri) takes its
// pictures through the Wayland grab switcher.Detect gives the backend.
func x11ScreenGrab(getenv func(string) string) switcher.ScreenGrab { return nil }
