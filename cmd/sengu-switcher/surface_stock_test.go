//go:build !sengugio

package main

import "testing"

func TestI3Socket(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for _, c := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"i3", map[string]string{"I3SOCK": "/run/i3"}, "/run/i3"},
		{"no i3", map[string]string{}, ""},
		{"sway", map[string]string{"SWAYSOCK": "/run/sway", "I3SOCK": "/run/i3", "WAYLAND_DISPLAY": "wayland-1"}, ""},
	} {
		if got := i3Socket(env(c.env)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
