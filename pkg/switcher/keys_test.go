package switcher

import (
	"reflect"
	"testing"
	"time"
)

// threeApps has apps a (a1, a2), b (b1), c (c1) in MRU order a, b, c.
func threeApps() *Model {
	m := NewModel(nil)
	m.SetWindows([]Window{win("a1", "a"), win("a2", "a"), win("b1", "b"), win("c1", "c")})
	m.Focused("c1", t0)
	m.Focused("b1", t0.Add(1*time.Second))
	m.Focused("a2", t0.Add(2*time.Second))
	m.Focused("a1", t0.Add(3*time.Second))
	return m
}

func at(ms int) time.Time { return t0.Add(10*time.Second + time.Duration(ms)*time.Millisecond) }

func press(c KeyCode) Key   { return Key{Code: c} }
func release(c KeyCode) Key { return Key{Code: c, Release: true} }

func focus(w, a string) []Action { return []Action{{Kind: ActFocus, WindowID: w, AppID: a}} }

func TestQuickTapFocusesPreviousWithoutMap(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	if got := s.Tick(at(60)); len(got) != 0 {
		t.Fatalf("early tick = %v", got)
	}
	got := s.Key(release(KeyAlt), at(80))
	if !reflect.DeepEqual(got, focus("b1", "b")) {
		t.Fatalf("got %v", got)
	}
	if got := s.Tick(at(200)); len(got) != 0 {
		t.Fatalf("tick after commit = %v", got)
	}
}

func TestHeldMapsAt120ms(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	got := s.Tick(at(120))
	if !reflect.DeepEqual(got, []Action{{Kind: ActMap}}) {
		t.Fatalf("got %v", got)
	}
	if got := s.Tick(at(200)); len(got) != 0 {
		t.Fatalf("second tick = %v", got)
	}
	got = s.Key(release(KeyAlt), at(300))
	if !reflect.DeepEqual(got, focus("b1", "b")) {
		t.Fatalf("got %v", got)
	}
}

func TestShiftTabStartsOnLastApp(t *testing.T) {
	s := threeApps().Begin(BeginPrevious, at(0))
	if sel := s.Selection(); sel != (Selection{App: 2}) {
		t.Fatalf("selection = %+v", sel)
	}
	s.Key(press(KeyShiftTab), at(300))
	if sel := s.Selection(); sel != (Selection{App: 1}) {
		t.Fatalf("selection = %+v", sel)
	}
}

func TestTabCyclesAndWraps(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	s.Key(press(KeyTab), at(300))
	s.Key(press(KeyTab), at(600))
	if sel := s.Selection(); sel != (Selection{App: 0}) {
		t.Fatalf("selection = %+v", sel)
	}
	s.Key(press(KeyRight), at(900))
	s.Key(press(KeyLeft), at(1000))
	s.Key(press(KeyLeft), at(1100))
	if sel := s.Selection(); sel != (Selection{App: 2}) {
		t.Fatalf("selection = %+v", sel)
	}
}

func TestDownEntersWindowsAndAboveTabCycles(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	s.Key(press(KeyLeft), at(300)) // app a
	s.Key(press(KeyDown), at(400))
	if sel := s.Selection(); sel != (Selection{App: 0, Window: 0, InWindows: true}) {
		t.Fatalf("selection = %+v", sel)
	}
	s.Key(press(KeyAboveTab), at(500))
	if sel := s.Selection(); sel != (Selection{App: 0, Window: 1, InWindows: true}) {
		t.Fatalf("selection = %+v", sel)
	}
	s.Key(press(KeyAboveTab), at(600))
	if sel := s.Selection(); sel.Window != 0 {
		t.Fatalf("above-tab wraps: %+v", sel)
	}
	s.Key(press(KeyRight), at(700))
	if sel := s.Selection(); sel.Window != 1 {
		t.Fatalf("right in windows: %+v", sel)
	}
	got := s.Key(release(KeyAlt), at(800))
	if !reflect.DeepEqual(got, focus("a2", "a")) {
		t.Fatalf("got %v", got)
	}
}

func TestUpLeavesWindows(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	s.Key(press(KeyDown), at(300))
	s.Key(press(KeyUp), at(400))
	if sel := s.Selection(); sel != (Selection{App: 1}) {
		t.Fatalf("selection = %+v", sel)
	}
}

func TestAltReleasedBeforeFocusCommits(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	s.Tick(at(120))
	if got := s.FocusIn(true, at(130)); len(got) != 0 {
		t.Fatalf("alt down: %v", got)
	}
	s2 := threeApps().Begin(BeginNext, at(0))
	got := s2.FocusIn(false, at(130))
	if !reflect.DeepEqual(got, focus("b1", "b")) {
		t.Fatalf("got %v", got)
	}
}

func TestTabFromBusAndKeyCountsOnce(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	// Begin came from the bus; the same press arrives as a key too.
	s.Key(press(KeyTab), at(20))
	if sel := s.Selection(); sel.App != 1 {
		t.Fatalf("begin+key moved twice: %+v", sel)
	}
	// Next press: bus first, key second.
	s.Bus(BeginNext, at(400))
	s.Key(press(KeyTab), at(430))
	if sel := s.Selection(); sel.App != 2 {
		t.Fatalf("bus+key: %+v", sel)
	}
	// Next press: key first, bus second.
	s.Key(press(KeyTab), at(800))
	s.Bus(BeginNext, at(830))
	if sel := s.Selection(); sel.App != 0 {
		t.Fatalf("key+bus: %+v", sel)
	}
	// Either path alone works, and a later press is a new step.
	s.Bus(BeginNext, at(1200))
	if sel := s.Selection(); sel.App != 1 {
		t.Fatalf("bus alone: %+v", sel)
	}
	s.Key(press(KeyTab), at(1600))
	if sel := s.Selection(); sel.App != 2 {
		t.Fatalf("key alone: %+v", sel)
	}
}

func TestBusPreviousSteps(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	s.Bus(BeginPrevious, at(400))
	if sel := s.Selection(); sel.App != 0 {
		t.Fatalf("selection = %+v", sel)
	}
}

func TestWClosesOnlyAWindow(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	if got := s.Key(press(KeyW), at(300)); len(got) != 0 {
		t.Fatalf("W on app row = %v", got)
	}
	s.Key(press(KeyDown), at(400))
	got := s.Key(press(KeyW), at(500))
	if !reflect.DeepEqual(got, []Action{{Kind: ActClose, WindowID: "b1", AppID: "b"}}) {
		t.Fatalf("got %v", got)
	}
}

func TestQQuitsApp(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	got := s.Key(press(KeyQ), at(300))
	if !reflect.DeepEqual(got, []Action{{Kind: ActQuit, AppID: "b"}}) {
		t.Fatalf("got %v", got)
	}
	// The session stays open until the windows are gone.
	if sel := s.Selection(); sel.App != 1 {
		t.Fatalf("selection = %+v", sel)
	}
}

func TestEscCancels(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	got := s.Key(press(KeyEsc), at(300))
	if !reflect.DeepEqual(got, []Action{{Kind: ActCancel}}) {
		t.Fatalf("got %v", got)
	}
	if got := s.Key(release(KeyAlt), at(400)); len(got) != 0 {
		t.Fatalf("alt release after cancel = %v", got)
	}
}

func TestKeyReleasesOtherThanAltAreIgnored(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	s.Key(release(KeyTab), at(100))
	s.Key(press(KeyAlt), at(110))
	if sel := s.Selection(); sel.App != 1 {
		t.Fatalf("selection = %+v", sel)
	}
}

func TestWindowClosedWhileOpen(t *testing.T) {
	m := threeApps()
	s := m.Begin(BeginAppWindows, at(0)) // app a, window a2
	if sel := s.Selection(); sel != (Selection{App: 0, Window: 1, InWindows: true}) {
		t.Fatalf("selection = %+v", sel)
	}
	m.SetWindows([]Window{win("a1", "a"), win("b1", "b"), win("c1", "c")})
	if sel := s.Selection(); sel != (Selection{App: 0, Window: 0, InWindows: true}) {
		t.Fatalf("after close: %+v", sel)
	}
	// The last window of the app goes: the tile is gone, the neighbour app
	// is selected on the app row.
	m.SetWindows([]Window{win("b1", "b"), win("c1", "c")})
	if sel := s.Selection(); sel != (Selection{App: 0}) {
		t.Fatalf("after tile gone: %+v", sel)
	}
	got := s.Key(release(KeyAlt), at(300))
	if !reflect.DeepEqual(got, focus("b1", "b")) {
		t.Fatalf("got %v", got)
	}
}

func TestSingleAppAndEmpty(t *testing.T) {
	empty := NewModel(nil).Begin(BeginNext, at(0))
	if empty == nil {
		t.Fatal("nil session")
	}
	if got := empty.Tick(at(500)); len(got) != 0 {
		t.Fatalf("empty tick = %v", got)
	}
	if got := empty.Key(release(KeyAlt), at(600)); len(got) != 0 {
		t.Fatalf("empty release = %v", got)
	}

	m := NewModel(nil)
	m.SetWindows([]Window{win("a1", "a"), win("a2", "a")})
	m.Focused("a2", t0)
	m.Focused("a1", t0.Add(time.Second))
	s := m.Begin(BeginNext, at(0))
	got := s.Key(release(KeyAlt), at(50))
	if !reflect.DeepEqual(got, focus("a2", "a")) {
		t.Fatalf("got %v", got)
	}
}

func TestAppWindowsBeginsOnSecondWindow(t *testing.T) {
	s := threeApps().Begin(BeginAppWindows, at(0))
	if sel := s.Selection(); sel != (Selection{App: 0, Window: 1, InWindows: true}) {
		t.Fatalf("selection = %+v", sel)
	}
	got := s.Key(release(KeyAlt), at(50))
	if !reflect.DeepEqual(got, focus("a2", "a")) {
		t.Fatalf("got %v", got)
	}
}

func TestAppWindowsOnOneWindowAppStaysOnIt(t *testing.T) {
	m := NewModel(nil)
	m.SetWindows([]Window{win("a1", "a")})
	s := m.Begin(BeginAppWindows, at(0))
	if sel := s.Selection(); sel != (Selection{InWindows: true}) {
		t.Fatalf("selection = %+v", sel)
	}
}

func TestRepeatedPairsStepOncePerPair(t *testing.T) {
	m := NewModel(nil)
	m.SetWindows([]Window{win("a", "a"), win("b", "b"), win("c", "c"), win("d", "d"), win("e", "e"), win("f", "f")})
	s := m.Begin(BeginNext, at(0)) // app 1
	// Both paths live, key repeat every 40 ms: bus, then key 5 ms later.
	for i := 1; i <= 4; i++ {
		s.Bus(BeginNext, at(i*40))
		s.Key(press(KeyTab), at(i*40+5))
		if sel := s.Selection(); sel.App != 1+i {
			t.Fatalf("pair %d: %+v", i, sel)
		}
	}
	// Key first, bus second, same rate.
	for i := 5; i <= 6; i++ {
		s.Key(press(KeyTab), at(i*40))
		s.Bus(BeginNext, at(i*40+5))
	}
	if sel := s.Selection(); sel.App != (1+6)%6 {
		t.Fatalf("key-first pairs: %+v", sel)
	}
}

func TestRepeatOnOneSourceStepsEveryTime(t *testing.T) {
	m := NewModel(nil)
	m.SetWindows([]Window{win("a", "a"), win("b", "b"), win("c", "c"), win("d", "d"), win("e", "e"), win("f", "f"), win("g", "g")})
	s := m.Begin(BeginNext, at(0))
	for i := 1; i <= 4; i++ {
		s.Bus(BeginNext, at(i*40))
	}
	if sel := s.Selection(); sel.App != 5 {
		t.Fatalf("bus only: %+v", sel)
	}
	s = m.Begin(BeginNext, at(1000))
	for i := 1; i <= 4; i++ {
		s.Key(press(KeyTab), at(1020+i*40))
	}
	if sel := s.Selection(); sel.App != 5 {
		t.Fatalf("key only: %+v", sel)
	}
}

func TestEmptiedWhileMappedCancels(t *testing.T) {
	m := threeApps()
	s := m.Begin(BeginNext, at(0))
	s.Tick(at(120))
	m.SetWindows(nil)
	got := s.Key(release(KeyAlt), at(300))
	if !reflect.DeepEqual(got, []Action{{Kind: ActCancel}}) {
		t.Fatalf("got %v", got)
	}
	if got := s.Key(press(KeyEsc), at(400)); len(got) != 0 {
		t.Fatalf("after done: %v", got)
	}
}

func TestEmptiedBeforeMapIsSilent(t *testing.T) {
	m := threeApps()
	s := m.Begin(BeginNext, at(0))
	m.SetWindows(nil)
	if got := s.Key(release(KeyAlt), at(50)); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestEscAfterEmptyingWhileMapped(t *testing.T) {
	m := threeApps()
	s := m.Begin(BeginNext, at(0))
	s.Tick(at(120))
	m.SetWindows(nil)
	got := s.Key(press(KeyEsc), at(300))
	if !reflect.DeepEqual(got, []Action{{Kind: ActCancel}}) {
		t.Fatalf("got %v", got)
	}
}

func TestFocusInAfterEmptyingWhileMappedCancels(t *testing.T) {
	m := threeApps()
	s := m.Begin(BeginNext, at(0))
	s.Tick(at(120))
	m.SetWindows(nil)
	got := s.FocusIn(false, at(300))
	if !reflect.DeepEqual(got, []Action{{Kind: ActCancel}}) {
		t.Fatalf("got %v", got)
	}
}

// The pointer: hovering a tile or card moves the selection there, a click
// focuses it at once, and Done says when the session is over.
func TestSelectAndPick(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	s.Select(Selection{App: 2})
	if sel := s.Selection(); sel != (Selection{App: 2}) {
		t.Fatalf("after hover on c: %+v", sel)
	}
	s.Select(Selection{App: 0, Window: 1, InWindows: true})
	if sel := s.Selection(); sel != (Selection{App: 0, Window: 1, InWindows: true}) {
		t.Fatalf("after hover on a2: %+v", sel)
	}
	// Out of range: ignored.
	s.Select(Selection{App: 7})
	if sel := s.Selection(); sel != (Selection{App: 0, Window: 1, InWindows: true}) {
		t.Fatalf("after a bad hover: %+v", sel)
	}
	if s.Done() {
		t.Fatal("done before a pick")
	}
	if got := s.Pick(Selection{App: 1}); !reflect.DeepEqual(got, focus("b1", "b")) {
		t.Fatalf("pick b = %v", got)
	}
	if !s.Done() {
		t.Fatal("not done after a pick")
	}
	if got := s.Key(release(KeyAlt), at(300)); len(got) != 0 {
		t.Fatalf("Alt after a pick = %v", got)
	}
}

func TestPickWindow(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	if got := s.Pick(Selection{App: 0, Window: 1, InWindows: true}); !reflect.DeepEqual(got, focus("a2", "a")) {
		t.Fatalf("pick a2 = %v", got)
	}
}

func TestEmptySessionIsDoneAfterAlt(t *testing.T) {
	s := NewModel(nil).Begin(BeginNext, at(0))
	if s.Done() {
		t.Fatal("done at once")
	}
	s.Key(release(KeyAlt), at(50))
	if !s.Done() {
		t.Fatal("not done after Alt")
	}
}

func TestPickOfAGoneTileDoesNothing(t *testing.T) {
	s := threeApps().Begin(BeginNext, at(0))
	if got := s.Pick(Selection{App: 9}); len(got) != 0 || s.Done() {
		t.Fatalf("pick of nothing = %v, done %v", got, s.Done())
	}
}

// A tile is named by its IDs as drawn: after an app closes, a click on
// its tile does nothing, though its index now names the neighbour.
func TestPickRefOfAClosedAppDoesNothing(t *testing.T) {
	m := threeApps()
	s := m.Begin(BeginNext, at(0))
	drawn := m.Apps() // a, b, c
	ref, ok := RefOf(drawn, Selection{App: 1})
	if !ok || ref != (Ref{AppID: "b"}) {
		t.Fatalf("RefOf = %+v %v", ref, ok)
	}
	m.SetWindows([]Window{win("a1", "a"), win("a2", "a"), win("c1", "c")})
	if got := s.PickRef(ref); len(got) != 0 || s.Done() {
		t.Fatalf("pick of the closed b = %v, done %v", got, s.Done())
	}
	// A window's card: by its window ID, wherever it moved.
	ref, _ = RefOf(drawn, Selection{App: 0, Window: 1, InWindows: true})
	if ref != (Ref{AppID: "a", WindowID: "a2"}) {
		t.Fatalf("RefOf card = %+v", ref)
	}
	if !s.SelectRef(Ref{AppID: "c"}) || s.Selection() != (Selection{App: 1}) {
		t.Fatalf("hover on c: %+v", s.Selection())
	}
	if s.SelectRef(Ref{AppID: "a", WindowID: "gone"}) {
		t.Fatal("hover on a gone window moved the selection")
	}
	if got := s.PickRef(ref); !reflect.DeepEqual(got, focus("a2", "a")) {
		t.Fatalf("pick a2 = %v", got)
	}
	if _, ok := RefOf(drawn, Selection{App: 5}); ok {
		t.Fatal("RefOf out of range")
	}
	if _, ok := RefOf(drawn, Selection{App: 0, Window: 4, InWindows: true}); ok {
		t.Fatal("RefOf card out of range")
	}
}
