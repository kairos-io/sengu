package main

import (
	"bufio"
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

// The portal's colour scheme, read in the background as the launcher
// does (cmd/sengu-launcher/background.go): a session draws the last value
// known and never waits on the portal.

const busTimeout = 2 * time.Second

const (
	portalName    = "org.freedesktop.portal.Desktop"
	portalPath    = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	settingsIface = "org.freedesktop.portal.Settings"
)

// scheme is the portal's colour scheme: dark unless the portal says light.
type scheme struct {
	light atomic.Bool
}

// dark is the last scheme known; it never blocks.
func (s *scheme) dark() bool { return !s.light.Load() }

// follow reads color-scheme once in the background, then follows the
// portal's SettingChanged signal. changed runs after each new value.
func (s *scheme) follow(conn *dbus.Conn, changed func()) {
	if conn == nil {
		return
	}
	set := func(v dbus.Variant) {
		if x, ok := schemeValue(v); ok && s.light.Swap(x == 2) != (x == 2) && changed != nil {
			changed()
		}
	}
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(settingsIface), dbus.WithMatchMember("SettingChanged")); err == nil {
		ch := make(chan *dbus.Signal, 8)
		conn.Signal(ch)
		go func() {
			for sig := range ch {
				if sig.Name != settingsIface+".SettingChanged" || len(sig.Body) < 3 {
					continue
				}
				ns, _ := sig.Body[0].(string)
				key, _ := sig.Body[1].(string)
				v, ok := sig.Body[2].(dbus.Variant)
				if ns == "org.freedesktop.appearance" && key == "color-scheme" && ok {
					set(v)
				}
			}
		}()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), busTimeout)
		defer cancel()
		var v dbus.Variant
		err := conn.Object(portalName, portalPath).CallWithContext(ctx, settingsIface+".ReadOne",
			dbus.FlagNoAutoStart, "org.freedesktop.appearance", "color-scheme").Store(&v)
		if err == nil {
			set(v)
		}
	}()
}

// schemeValue unwraps color-scheme: a uint32, in a variant (ReadOne) or in
// a variant in a variant (the older Read).
func schemeValue(v dbus.Variant) (uint32, bool) {
	for range 3 {
		switch x := v.Value().(type) {
		case uint32:
			return x, true
		case dbus.Variant:
			v = x
			continue
		}
		break
	}
	return 0, false
}

// sessionDesktop is the desktop's name, lowercased (sway, i3, niri,
// cosmic): DESKTOP_NAME, else SESSION, in /etc/sengu/session, else the
// first name of XDG_CURRENT_DESKTOP.
func sessionDesktop(read func(string) ([]byte, error), getenv func(string) string) string {
	if b, err := read("/etc/sengu/session"); err == nil {
		vals := map[string]string{}
		sc := bufio.NewScanner(strings.NewReader(string(b)))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if ok {
				vals[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
			}
		}
		for _, k := range []string{"DESKTOP_NAME", "SESSION"} {
			if v := vals[k]; v != "" {
				return strings.ToLower(v)
			}
		}
	}
	d, _, _ := strings.Cut(getenv("XDG_CURRENT_DESKTOP"), ":")
	return strings.ToLower(d)
}
