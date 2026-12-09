package switcher

import (
	"reflect"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func win(id, app string) Window { return Window{ID: id, AppID: app, Title: id} }

func ids(ws []Window) []string {
	var out []string
	for _, w := range ws {
		out = append(out, w.ID)
	}
	return out
}

func appIDs(as []App) []string {
	var out []string
	for _, a := range as {
		out = append(out, a.ID)
	}
	return out
}

func TestAppsGroupedByAppIDInMRUOrder(t *testing.T) {
	m := NewModel(nil)
	m.SetWindows([]Window{win("A1", "a"), win("B1", "b"), win("A2", "a")})
	m.Focused("A1", t0)
	m.Focused("B1", t0.Add(time.Second))
	m.Focused("A2", t0.Add(2*time.Second))
	apps := m.Apps()
	if got := appIDs(apps); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("apps = %v", got)
	}
	if got := ids(apps[0].Windows); !reflect.DeepEqual(got, []string{"A2", "A1"}) {
		t.Fatalf("a windows = %v", got)
	}
}

func TestFocusedFlagWins(t *testing.T) {
	m := NewModel(nil)
	b := win("B1", "b")
	b.Focused = true
	m.SetWindows([]Window{win("A1", "a"), b})
	m.Focused("A1", t0)
	if got := appIDs(m.Apps()); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("apps = %v", got)
	}
}

func TestExcludedAppIDs(t *testing.T) {
	m := NewModel([]string{"sengu-switcher", "sengu-launcher"})
	m.SetWindows([]Window{win("S", "sengu-switcher"), win("L", "sengu-launcher"), win("A1", "a")})
	if got := appIDs(m.Apps()); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("apps = %v", got)
	}
}

func TestNeverFocusedWindowsFollowInDesktopOrder(t *testing.T) {
	m := NewModel(nil)
	m.SetWindows([]Window{win("C1", "c"), win("A1", "a"), win("B1", "b"), win("A2", "a")})
	m.Focused("B1", t0)
	apps := m.Apps()
	if got := appIDs(apps); !reflect.DeepEqual(got, []string{"b", "c", "a"}) {
		t.Fatalf("apps = %v", got)
	}
	m.Focused("A2", t0.Add(time.Second))
	apps = m.Apps()
	if got := ids(apps[0].Windows); !reflect.DeepEqual(got, []string{"A2", "A1"}) {
		t.Fatalf("a windows = %v", got)
	}
}

func TestScratchpadWindowsListed(t *testing.T) {
	m := NewModel(nil)
	s := win("S1", "term")
	s.Scratchpad = true
	s.Minimized = true
	m.SetWindows([]Window{s})
	apps := m.Apps()
	if len(apps) != 1 || len(apps[0].Windows) != 1 || !apps[0].Windows[0].Scratchpad {
		t.Fatalf("apps = %+v", apps)
	}
}

func TestFocusSurvivesSetWindows(t *testing.T) {
	m := NewModel(nil)
	m.SetWindows([]Window{win("A1", "a"), win("B1", "b")})
	m.Focused("B1", t0)
	m.SetWindows([]Window{win("A1", "a"), win("B1", "b")})
	if got := appIDs(m.Apps()); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("apps = %v", got)
	}
}
