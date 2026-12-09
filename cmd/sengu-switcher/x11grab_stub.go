//go:build nox11

package main

// openXConn: the build without X11 (sway, COSMIC, niri) never grabs the
// keyboard; its window reads the keys, and patch 0004 tells it about an
// Alt released before it got them.
func openXConn(getenv func(string) string) (xconn, error) {
	return nil, errNoGrab
}
