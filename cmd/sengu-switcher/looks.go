package main

import (
	"image"

	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kairos-io/sengu/pkg/launcher"
)

// reloadEvery is how often an app ID with no desktop entry may make the
// entries be read again: a Flatpak installed since the daemon started.
const reloadEvery = 30 * time.Second

// desktopLooks finds an app's name and icon from the desktop entries and
// the icon theme, as the launcher does (pkg/launcher). Icons load in the
// background; changed redraws the window when one lands.
type desktopLooks struct {
	getenv  func(string) string
	icons   *launcher.Icons
	changed func()
	sem     chan struct{}

	mu       sync.Mutex
	apps     []launcher.Result
	loadedAt time.Time
	loading  bool
	matched  map[string]matchEntry
	cache    map[iconKey]*iconEntry
}

type matchEntry struct {
	r  launcher.Result
	ok bool
}

type iconKey struct {
	appID string
	px    int
}

type iconEntry struct {
	done bool
	img  image.Image
}

func newDesktopLooks(getenv func(string) string, changed func()) *desktopLooks {
	l := &desktopLooks{getenv: getenv, icons: launcher.NewIcons(getenv), changed: changed,
		sem: make(chan struct{}, 2), matched: map[string]matchEntry{}, cache: map[iconKey]*iconEntry{}}
	l.reload()
	return l
}

// reload reads the desktop entries in the background.
func (l *desktopLooks) reload() {
	l.mu.Lock()
	if l.loading {
		l.mu.Unlock()
		return
	}
	l.loading = true
	l.mu.Unlock()
	go func() {
		apps, _ := launcher.LoadApps(launcher.AppDirs(l.getenv), l.getenv("XDG_CURRENT_DESKTOP"))
		l.icons.Reset()
		l.mu.Lock()
		l.apps, l.loadedAt, l.loading = apps, time.Now(), false
		l.matched = map[string]matchEntry{}
		for k, e := range l.cache {
			if e.done && e.img == nil {
				delete(l.cache, k)
			}
		}
		l.mu.Unlock()
		if l.changed != nil {
			l.changed()
		}
	}()
}

// entry is appID's desktop entry. A miss reads the entries again, at most
// every reloadEvery.
func (l *desktopLooks) entry(appID string) (launcher.Result, bool) {
	l.mu.Lock()
	m, ok := l.matched[appID]
	if !ok {
		m.r, m.ok = launcher.MatchApp(l.apps, appID)
		if l.apps != nil {
			l.matched[appID] = m
		}
	}
	stale := !m.ok && !l.loadedAt.IsZero() && time.Since(l.loadedAt) > reloadEvery
	l.mu.Unlock()
	if stale {
		l.reload()
	}
	return m.r, m.ok
}

// Name is the desktop entry's name, else the app ID made readable.
func (l *desktopLooks) Name(appID string) string {
	if r, ok := l.entry(appID); ok {
		return r.Title
	}
	return prettyAppID(appID)
}

// Icon is the app's icon at px, loaded in the background on first use.
func (l *desktopLooks) Icon(appID string, px int) (image.Image, bool) {
	k := iconKey{appID, px}
	l.mu.Lock()
	e, have := l.cache[k]
	if have {
		img := e.img
		l.mu.Unlock()
		return img, img != nil
	}
	e = &iconEntry{}
	l.cache[k] = e
	l.mu.Unlock()
	go func() {
		name := appID
		if r, ok := l.entry(appID); ok && r.Icon != "" {
			name = r.Icon
		}
		l.sem <- struct{}{}
		img := l.icons.Load(name, px)
		<-l.sem
		l.mu.Lock()
		e.done, e.img = true, img
		l.mu.Unlock()
		if img != nil && l.changed != nil {
			l.changed()
		}
	}()
	return nil, false
}

// prettyAppID is an app ID as a name: the last part of a reverse-DNS ID,
// capitalised ("org.gnome.Nautilus" is "Nautilus", "foot" is "Foot").
func prettyAppID(id string) string {
	if i := strings.LastIndexByte(id, '.'); i >= 0 && i < len(id)-1 {
		id = id[i+1:]
	}
	r, n := utf8.DecodeRuneInString(id)
	if r == utf8.RuneError {
		return id
	}
	return string(unicode.ToUpper(r)) + id[n:]
}
