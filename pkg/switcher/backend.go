package switcher

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"strings"
	"time"
)

// EventKind says what changed on the desktop.
type EventKind int

const (
	// EvFocus: a window got focus.
	EvFocus EventKind = iota
	// EvNew: a window appeared.
	EvNew
	// EvClose: a window went away.
	EvClose
	// EvTitle: a window changed its title.
	EvTitle
	// EvWorkspace: workspace focus changed, or a window moved to another one.
	EvWorkspace
)

// Event is one desktop change. Window holds what the backend knows about the
// window the event is about; for EvWorkspace it may only carry Workspace.
type Event struct {
	Kind   EventKind
	Window Window
}

// Picture is a captured image of one window.
type Picture struct {
	WindowID string
	Img      image.Image
	At       time.Time
}

// Backend is the desktop side of the switcher.
type Backend interface {
	// Windows lists the top-level windows, in the desktop's own order.
	Windows(ctx context.Context) ([]Window, error)
	// Events streams desktop changes until ctx ends, then closes the channel.
	Events(ctx context.Context) (<-chan Event, error)
	// Focus brings a window to the front.
	Focus(ctx context.Context, w Window) error
	// Close asks the desktop to close the window with this ID.
	Close(ctx context.Context, id string) error
	// Capture sends a picture per window, scaled to at most maxW pixels wide,
	// and closes the channel when done.
	Capture(ctx context.Context, ids []string, maxW int) <-chan Picture
}

// ErrGaveUp is wrapped by a backend's errors once it stopped trying to
// reach the desktop for good (the COSMIC helper failed too often): asking
// again will not help.
var ErrGaveUp = errors.New("switcher: the desktop backend gave up")

// LiveCapturer is a Backend that pictures any window live, minimised or on
// another workspace too (COSMIC). The switcher takes its pictures only when
// it opens, never after a focus or workspace change.
type LiveCapturer interface {
	CapturesLive() bool
}

// Detect picks the backend for the running desktop from its environment.
func Detect(getenv func(string) string) (Backend, error) {
	// sway and niri picture windows through wlr-screencopy; i3 has no
	// Wayland, and the daemon gives it an X11 grab (WithScreenGrab).
	var wayland ScreenGrab
	if getenv("WAYLAND_DISPLAY") != "" {
		wayland = WaylandScreencopy(WaylandSocket(getenv))
	}
	if s := getenv("SWAYSOCK"); s != "" {
		return WithScreenGrab(NewI3IPC(s), wayland), nil
	}
	if s := getenv("I3SOCK"); s != "" {
		return NewI3IPC(s), nil
	}
	if s := getenv("NIRI_SOCKET"); s != "" {
		return WithScreenGrab(NewNiri(s), wayland), nil
	}
	// COSMIC last: a compositor started from a COSMIC login (niri, sway)
	// may keep XDG_CURRENT_DESKTOP, but sets its own socket.
	if strings.Contains(strings.ToUpper(getenv("XDG_CURRENT_DESKTOP")), "COSMIC") {
		if _, err := os.Stat(cosmicHelper); err != nil {
			return nil, fmt.Errorf("switcher: COSMIC needs its helper: %w", err)
		}
		return NewCosmic(cosmicHelper), nil
	}
	return nil, errors.New("switcher: no supported desktop found (set SWAYSOCK, I3SOCK or NIRI_SOCKET, or run COSMIC)")
}
