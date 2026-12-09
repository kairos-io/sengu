package switcher

import "time"

// QuickTap is how long after the first Alt+Tab the panel's first frame is
// due. Alt released before that focuses the selection without mapping it.
const QuickTap = 120 * time.Millisecond

// dedupe is the window in which the same press seen on the bus and as a key
// event counts once.
const dedupe = 50 * time.Millisecond

// BeginKind is how a session opens, and what one bus step does.
type BeginKind int

const (
	// BeginNext is Alt+Tab: previous app selected, further steps go forward.
	BeginNext BeginKind = iota
	// BeginPrevious is Alt+Shift+Tab: last app selected, steps go back.
	BeginPrevious
	// BeginAppWindows is Alt+` : the current app's windows, second window.
	BeginAppWindows
)

// KeyCode names the keys the panel reacts to. KeyAboveTab is the key above
// Tab by hardware code, not by character.
type KeyCode int

const (
	KeyTab KeyCode = iota
	KeyShiftTab
	KeyLeft
	KeyRight
	KeyUp
	KeyDown
	KeyAboveTab
	KeyW
	KeyQ
	KeyEsc
	KeyAlt
)

// Key is one key event.
type Key struct {
	Code    KeyCode
	Release bool
}

// ActionKind says what the daemon must do.
type ActionKind int

const (
	ActNone ActionKind = iota
	// ActMap: show the panel.
	ActMap
	// ActFocus: focus WindowID and hide the panel.
	ActFocus
	// ActClose: close WindowID.
	ActClose
	// ActQuit: close every window of AppID.
	ActQuit
	// ActCancel: hide the panel, change nothing.
	ActCancel
)

// Action is one instruction from the session to the daemon.
type Action struct {
	Kind     ActionKind
	WindowID string
	AppID    string
}

// Selection is the highlighted tile. Window is 0 on the app row.
type Selection struct {
	App       int
	Window    int
	InWindows bool
}

// Session is one open switcher, from the first Alt+Tab to Alt released.
// It follows the model live, so windows that come and go update it.
type Session struct {
	m       *Model
	started time.Time
	mapped  bool
	done    bool
	empty   bool

	// The selection is kept by ID so it survives a changing model. app and
	// win are the last known indexes, used to pick a neighbour when the
	// selected app or window disappears.
	appID string
	winID string
	inWin bool
	app   int
	win   int

	// pending is the last step per kind, until its twin from the other
	// source consumes it.
	pending map[BeginKind]pendingStep
}

// source is where a Tab-like event came from.
type source int

const (
	fromBus source = iota
	fromKey
)

type pendingStep struct {
	src source
	at  time.Time
	set bool
}

// Begin opens a session. With no windows it returns a session that never
// maps and whose Alt release does nothing.
func (m *Model) Begin(kind BeginKind, now time.Time) *Session {
	s := &Session{
		m:       m,
		started: now,
		pending: map[BeginKind]pendingStep{kind: {src: fromBus, at: now, set: true}},
	}
	apps := m.Apps()
	if len(apps) == 0 {
		s.empty = true
		return s
	}
	switch {
	case kind == BeginAppWindows:
		s.inWin = true
		s.win = min(1, len(apps[0].Windows)-1)
	case len(apps) == 1:
		// One app: cycle its windows, starting on the second.
		s.inWin = true
		s.win = min(1, len(apps[0].Windows)-1)
	case kind == BeginPrevious:
		s.app = len(apps) - 1
	default:
		s.app = 1
	}
	s.pin(apps)
	return s
}

// pin records the IDs of the selection at the current indexes.
func (s *Session) pin(apps []App) {
	s.appID = apps[s.app].ID
	s.winID = ""
	if s.inWin {
		s.winID = apps[s.app].Windows[s.win].ID
	}
}

// refresh re-resolves the selection against the live model and returns the
// current apps. It returns nil when nothing is left.
func (s *Session) refresh() []App {
	apps := s.m.Apps()
	if len(apps) == 0 {
		s.empty = true
		return nil
	}
	ai := -1
	for i, a := range apps {
		if a.ID == s.appID {
			ai = i
			break
		}
	}
	if ai < 0 {
		// The tile is gone: take its neighbour, on the app row.
		ai = min(s.app, len(apps)-1)
		s.inWin = false
		s.win = 0
	}
	s.app = ai
	if s.inWin {
		wi := -1
		for i, w := range apps[ai].Windows {
			if w.ID == s.winID {
				wi = i
				break
			}
		}
		if wi < 0 {
			wi = min(s.win, len(apps[ai].Windows)-1)
		}
		s.win = wi
	}
	s.pin(apps)
	return apps
}

// Selection returns the highlighted tile.
func (s *Session) Selection() Selection {
	if s.done || s.empty {
		return Selection{App: s.app, Window: s.win, InWindows: s.inWin}
	}
	s.refresh()
	return Selection{App: s.app, Window: s.win, InWindows: s.inWin}
}

// live reports whether the session can still act.
func (s *Session) live() bool { return !s.done && !s.empty }

// pair decides whether an event is the twin of a pending event from the
// other source. A twin consumes the pending event and does not step.
// Otherwise the event steps and becomes the pending one. Pairing instead of
// a time window keeps key repeat intact: each repeat has its own twin.
func (s *Session) pair(kind BeginKind, src source, now time.Time) (step bool) {
	p := s.pending[kind]
	if p.set && p.src != src && now.Sub(p.at) >= 0 && now.Sub(p.at) < dedupe {
		s.pending[kind] = pendingStep{}
		return false
	}
	s.pending[kind] = pendingStep{src: src, at: now, set: true}
	return true
}

// Bus handles a step the desktop's key binding sent over D-Bus.
func (s *Session) Bus(kind BeginKind, now time.Time) []Action {
	if !s.live() {
		return nil
	}
	if s.pair(kind, fromBus, now) {
		s.step(kind)
	}
	return nil
}

// Tick drives the quick-tap timer: it emits ActMap once, QuickTap after
// the session began.
func (s *Session) Tick(now time.Time) []Action {
	if !s.live() || s.mapped || now.Sub(s.started) < QuickTap {
		return nil
	}
	s.mapped = true
	return []Action{{Kind: ActMap}}
}

// FocusIn is called when the panel gets keyboard focus. If Alt was already
// released by then, the selection is committed.
func (s *Session) FocusIn(altDown bool, now time.Time) []Action {
	if s.done || altDown {
		return nil
	}
	return s.commit()
}

// Key handles one key event from the panel.
func (s *Session) Key(k Key, now time.Time) []Action {
	if s.done {
		return nil
	}
	if !s.empty {
		s.refresh()
	}
	if s.empty {
		// Nothing left to act on, but a mapped panel still needs a hide.
		if (k.Code == KeyAlt && k.Release) || (k.Code == KeyEsc && !k.Release) {
			return s.finish()
		}
		return nil
	}
	if k.Release {
		if k.Code == KeyAlt {
			return s.commit()
		}
		return nil
	}
	switch k.Code {
	case KeyTab:
		return s.keyStep(BeginNext, now)
	case KeyShiftTab:
		return s.keyStep(BeginPrevious, now)
	case KeyAboveTab:
		return s.keyStep(BeginAppWindows, now)
	case KeyDown:
		s.enterWindows()
	case KeyUp:
		s.inWin = false
		s.win = 0
	case KeyRight:
		s.move(1)
	case KeyLeft:
		s.move(-1)
	case KeyW:
		if s.refresh() != nil && s.inWin {
			return []Action{{Kind: ActClose, WindowID: s.winID, AppID: s.appID}}
		}
	case KeyQ:
		if s.refresh() != nil {
			return []Action{{Kind: ActQuit, AppID: s.appID}}
		}
	case KeyEsc:
		s.done = true
		return []Action{{Kind: ActCancel}}
	}
	return nil
}

// finish ends a session that has nothing to focus. A mapped panel is told
// to hide with ActCancel.
func (s *Session) finish() []Action {
	s.done = true
	if s.mapped {
		return []Action{{Kind: ActCancel}}
	}
	return nil
}

// keyStep is a Tab-like key; it is skipped when the bus sent the same press.
func (s *Session) keyStep(kind BeginKind, now time.Time) []Action {
	if s.pair(kind, fromKey, now) {
		s.step(kind)
	}
	return nil
}

// step moves the selection one Tab press: to the next or previous app, or
// through the windows of the one app there is. Alt+` always walks windows.
func (s *Session) step(kind BeginKind) {
	apps := s.refresh()
	if apps == nil {
		return
	}
	switch {
	case kind == BeginAppWindows:
		s.enterWindows()
	case len(apps) == 1:
		s.move(map[BeginKind]int{BeginNext: 1, BeginPrevious: -1}[kind])
	case kind == BeginNext:
		s.inWin, s.win = false, 0
		s.app = (s.app + 1) % len(apps)
		s.pin(apps)
	default:
		s.inWin, s.win = false, 0
		s.app = (s.app + len(apps) - 1) % len(apps)
		s.pin(apps)
	}
}

// enterWindows goes into the window row on the most recent window, or on
// the next one when already there.
func (s *Session) enterWindows() {
	apps := s.refresh()
	if apps == nil {
		return
	}
	if s.inWin {
		s.win = (s.win + 1) % len(apps[s.app].Windows)
	} else {
		s.inWin, s.win = true, 0
	}
	s.pin(apps)
}

// move goes to the previous or next tile of the active row, wrapping.
func (s *Session) move(d int) {
	apps := s.refresh()
	if apps == nil {
		return
	}
	if s.inWin {
		n := len(apps[s.app].Windows)
		s.win = (s.win + d + n) % n
	} else {
		n := len(apps)
		s.app = (s.app + d + n) % n
	}
	s.pin(apps)
}

// commit ends the session by focusing the selected window. On the app row
// that is the app's most recent window.
func (s *Session) commit() []Action {
	apps := s.refresh()
	if apps == nil {
		return s.finish()
	}
	s.done = true
	w := apps[s.app].Windows[0]
	if s.inWin {
		w = apps[s.app].Windows[s.win]
	}
	return []Action{{Kind: ActFocus, WindowID: w.ID, AppID: w.AppID}}
}

// Done reports whether the session is over: focused, cancelled, or ended
// with nothing to focus. The daemon hides the panel then.
func (s *Session) Done() bool { return s.done }

// Select moves the selection to sel, as the pointer over a tile or a card
// does. A selection that is not on the live model is ignored (false).
func (s *Session) Select(sel Selection) bool {
	if !s.live() {
		return false
	}
	apps := s.refresh()
	if apps == nil || sel.App < 0 || sel.App >= len(apps) {
		return false
	}
	if sel.InWindows && (sel.Window < 0 || sel.Window >= len(apps[sel.App].Windows)) {
		return false
	}
	s.app, s.inWin, s.win = sel.App, sel.InWindows, 0
	if sel.InWindows {
		s.win = sel.Window
	}
	s.pin(apps)
	return true
}

// Pick is a click: it selects sel and focuses it at once. A click on a
// tile that is gone does nothing.
func (s *Session) Pick(sel Selection) []Action {
	if !s.Select(sel) {
		return nil
	}
	return s.commit()
}

// Ref names a tile by ID, as the panel drew it: the app, and the window
// for a card ("" for the app's tile). The pointer's hover and click carry
// a Ref, not an index: a window that closes between a frame and a click
// shifts the indexes, and an index would then name its neighbour.
type Ref struct {
	AppID    string
	WindowID string
}

// RefOf is the tile at sel in apps (the list the panel drew); ok is false
// when sel is not in it.
func RefOf(apps []App, sel Selection) (Ref, bool) {
	if sel.App < 0 || sel.App >= len(apps) {
		return Ref{}, false
	}
	a := apps[sel.App]
	if !sel.InWindows {
		return Ref{AppID: a.ID}, true
	}
	if sel.Window < 0 || sel.Window >= len(a.Windows) {
		return Ref{}, false
	}
	return Ref{AppID: a.ID, WindowID: a.Windows[sel.Window].ID}, true
}

// SelectRef moves the selection to the tile r names in the live model. A
// tile that is gone is ignored (false).
func (s *Session) SelectRef(r Ref) bool {
	if !s.live() {
		return false
	}
	apps := s.refresh()
	for i, a := range apps {
		if a.ID != r.AppID {
			continue
		}
		if r.WindowID == "" {
			return s.Select(Selection{App: i})
		}
		for j, w := range a.Windows {
			if w.ID == r.WindowID {
				return s.Select(Selection{App: i, Window: j, InWindows: true})
			}
		}
		return false
	}
	return false
}

// PickRef is a click on the tile r names: it selects it and focuses it at
// once. A click on a tile that is gone does nothing.
func (s *Session) PickRef(r Ref) []Action {
	if !s.SelectRef(r) {
		return nil
	}
	return s.commit()
}
