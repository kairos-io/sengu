package main

import (
	"errors"
	"strings"
	"testing"

	"gioui.org/io/key"

	"github.com/kairos-io/sengu/pkg/shortcuts"
)

func TestComboFromKey(t *testing.T) {
	cases := []struct {
		name key.Name
		mods key.Modifiers
		want string
		err  error
	}{
		{"T", key.ModSuper | key.ModShift, "Super+Shift+t", nil},
		{"5", key.ModCtrl | key.ModAlt, "Ctrl+Alt+5", nil},
		{key.NameReturn, key.ModSuper, "Super+Return", nil},
		{key.NameSpace, key.ModSuper, "Super+space", nil},
		{key.NameLeftArrow, key.ModSuper, "Super+Left", nil},
		{key.NamePageUp, key.ModAlt, "Alt+Prior", nil},
		{key.NameDeleteForward, key.ModCtrl | key.ModAlt, "Ctrl+Alt+Delete", nil},
		{"`", key.ModSuper, "Super+grave", nil},
		{"F5", key.ModSuper, "Super+F5", nil},
		{"T", 0, "", errNeedModifier},
		{"T", key.ModShift, "", errNeedModifier},
		{"F13", key.ModSuper, "", errBadKey},
		{key.NameEscape, key.ModSuper, "", errBadKey},
		{"é", key.ModSuper, "", errBadKey},
	}
	for _, c := range cases {
		got, err := ComboFromKey(c.name, c.mods)
		if got != c.want || !errors.Is(err, c.err) && err != c.err {
			t.Errorf("ComboFromKey(%q, %v) = %q, %v; want %q, %v", c.name, c.mods, got, err, c.want, c.err)
		}
	}
}

func TestComboLabel(t *testing.T) {
	for in, want := range map[string]string{
		"Super+Shift+t":   "Super + Shift + T",
		"Ctrl+Alt+Delete": "Ctrl + Alt + Delete",
		"Super+5":         "Super + 5",
	} {
		if got := ComboLabel(in); got != want {
			t.Errorf("ComboLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseSheet(t *testing.T) {
	rows, err := ParseSheet(strings.NewReader("# c\n\nApps\tSuper + D\tOpen apps\n"))
	if err != nil || len(rows) != 1 || rows[0] != (SheetRow{"Apps", "Super + D", "Open apps"}) {
		t.Fatalf("got %v, %v", rows, err)
	}
	if _, err := ParseSheet(strings.NewReader("a\tb\n")); err == nil {
		t.Error("a short line must fail")
	}
}

// The Gio key table and pkg/shortcuts' keysyms are the same set, so a
// key the page captures is one the list file loads, and back.
func TestKeyNamesMatchTheKeysyms(t *testing.T) {
	seen := map[string]bool{}
	for n, v := range keyNames {
		if !shortcuts.Keysyms[v] {
			t.Errorf("keyNames[%q] = %q is not in shortcuts.Keysyms", n, v)
		}
		seen[v] = true
	}
	for v := range shortcuts.Keysyms {
		if !seen[v] {
			t.Errorf("shortcuts.Keysyms has %q, which no Gio key makes", v)
		}
	}
}

func TestCheckShortcut(t *testing.T) {
	taken := map[string]bool{"Super+Return": true}
	list := []Shortcut{{Combo: "Super+t", Name: "Terminal", Command: "foot"}}
	ok := Shortcut{Combo: "Super+y", Name: "Mail", Command: "mail"}
	many := make([]Shortcut, 50)
	for i := range many {
		many[i] = Shortcut{Combo: []string{"Super+", "Ctrl+", "Alt+"}[i/26] + string(rune('a'+i%26)), Name: "x", Command: "y"}
	}
	cases := []struct {
		name string
		s    Shortcut
		list []Shortcut
		self int
		want error
	}{
		{"ok", ok, list, -1, nil},
		{"self", Shortcut{Combo: "Super+t", Name: "Terminal 2", Command: "foot"}, list, 0, nil},
		{"nomod", Shortcut{Combo: "t", Name: "a", Command: "b"}, list, -1, errNeedModifier},
		{"shift", Shortcut{Combo: "Shift+t", Name: "a", Command: "b"}, list, -1, errNeedModifier},
		{"badkey", Shortcut{Combo: "Super+a b", Name: "a", Command: "b"}, list, -1, errBadKey},
		{"noname", Shortcut{Combo: "Super+y", Name: " ", Command: "b"}, list, -1, errNoName},
		{"longname", Shortcut{Combo: "Super+y", Name: strings.Repeat("é", 81), Command: "b"}, list, -1, errLongName},
		{"nocmd", Shortcut{Combo: "Super+y", Name: "a", Command: ""}, list, -1, errNoCommand},
		{"longcmd", Shortcut{Combo: "Super+y", Name: "a", Command: strings.Repeat("x", 1025)}, list, -1, errLongCommand},
		{"nl", Shortcut{Combo: "Super+y", Name: "a", Command: "x\ny"}, list, -1, errMultiLine},
		{"desktop", Shortcut{Combo: "Super+Return", Name: "a", Command: "b"}, list, -1, errTakenDesktop},
		{"many", ok, many, -1, errTooMany},
		{"many edit", Shortcut{Combo: "Super+a", Name: "x", Command: "y"}, many, 0, nil},
	}
	for _, c := range cases {
		if err := CheckShortcut(c.s, c.list, c.self, taken); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	err := CheckShortcut(Shortcut{Combo: "Super+t", Name: "a", Command: "b"}, list, -1, taken)
	if err == nil || !strings.Contains(err.Error(), "Terminal") {
		t.Errorf("duplicate: %v", err)
	}
}
