package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/key"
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

func TestLoadSaveRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "shortcuts.tsv")
	list := []Shortcut{{"Super+t", "Terminal", "foot"}, {"Super+Shift+grave", "Odd", `echo "a\b"; ls, x`}}
	if err := SaveShortcuts(p, list); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	got, warns := LoadShortcuts(p)
	if len(warns) != 0 || len(got) != 2 || got[1] != list[1] {
		t.Fatalf("got %v %v", got, warns)
	}
	b, _ := os.ReadFile(p)
	bad := string(b) + "no tabs here\nCtrl\tx\ty\nSuper+t\tdup\tfoot\nShift+a\tn\tc\nSuper+x\t\tfoot\nSuper+Frob\tf\tc\nSuper+T\tt\tc\nSuper+Shift\ts\tc\nSuper+F13\tf\tc\n"
	os.WriteFile(p, []byte(bad), 0o600)
	got, warns = LoadShortcuts(p)
	if len(got) != 2 || len(warns) != 9 {
		t.Fatalf("got %v, %d warnings %v", got, len(warns), warns)
	}
	if g, w := LoadShortcuts(filepath.Join(t.TempDir(), "none")); g != nil || w != nil {
		t.Error("a missing file is an empty list")
	}
	if err := SaveShortcuts(p, []Shortcut{{"Super+t", "a\tb", "c"}}); err == nil {
		t.Error("a tab must be refused")
	}
}

func TestCheckShortcut(t *testing.T) {
	taken := map[string]bool{"Super+Return": true}
	list := []Shortcut{{"Super+t", "Terminal", "foot"}}
	ok := Shortcut{"Super+y", "Mail", "mail"}
	many := make([]Shortcut, 50)
	for i := range many {
		many[i] = Shortcut{[]string{"Super+", "Ctrl+", "Alt+"}[i/26] + string(rune('a'+i%26)), "x", "y"}
	}
	cases := []struct {
		name string
		s    Shortcut
		list []Shortcut
		self int
		want error
	}{
		{"ok", ok, list, -1, nil},
		{"self", Shortcut{"Super+t", "Terminal 2", "foot"}, list, 0, nil},
		{"nomod", Shortcut{"t", "a", "b"}, list, -1, errNeedModifier},
		{"shift", Shortcut{"Shift+t", "a", "b"}, list, -1, errNeedModifier},
		{"badkey", Shortcut{"Super+a b", "a", "b"}, list, -1, errBadKey},
		{"noname", Shortcut{"Super+y", " ", "b"}, list, -1, errNoName},
		{"longname", Shortcut{"Super+y", strings.Repeat("é", 81), "b"}, list, -1, errLongName},
		{"nocmd", Shortcut{"Super+y", "a", ""}, list, -1, errNoCommand},
		{"longcmd", Shortcut{"Super+y", "a", strings.Repeat("x", 1025)}, list, -1, errLongCommand},
		{"nl", Shortcut{"Super+y", "a", "x\ny"}, list, -1, errMultiLine},
		{"desktop", Shortcut{"Super+Return", "a", "b"}, list, -1, errTakenDesktop},
		{"many", ok, many, -1, errTooMany},
		{"many edit", Shortcut{"Super+a", "x", "y"}, many, 0, nil},
	}
	for _, c := range cases {
		if err := CheckShortcut(c.s, c.list, c.self, taken); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	err := CheckShortcut(Shortcut{"Super+t", "a", "b"}, list, -1, taken)
	if err == nil || !strings.Contains(err.Error(), "Terminal") {
		t.Errorf("duplicate: %v", err)
	}
}

func TestLoadTaken(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bindings.txt")
	os.WriteFile(p, []byte("# h\n\nSuper+Return\nAlt+grave\n"), 0o644)
	m := LoadTaken(p)
	if len(m) != 2 || !m["Alt+grave"] {
		t.Errorf("%v", m)
	}
	if m := LoadTaken(p + "x"); m == nil || len(m) != 0 {
		t.Errorf("%v", m)
	}
}

var testList = []Shortcut{
	{"Super+Shift+t", "Odd", `echo "a\b"; ls, x`},
	{"Super+grave", "Grave", "foot"},
	{"Ctrl+Alt+Delete", "Del", "lock"},
}

func TestDesktopFileSway(t *testing.T) {
	p, c, ok := DesktopFile("sway", testList)
	want := "# Written by Sengu System from ~/.config/sengu/shortcuts.tsv. Do not edit.\n" +
		`bindsym Mod4+Shift+t exec "echo \"a\\b\"; ls, x"` + "\n" +
		`bindsym Mod4+grave exec "foot"` + "\n" +
		`bindsym Ctrl+Mod1+Delete exec "lock"` + "\n"
	if !ok || p != ".config/sway/sengu-shortcuts.conf" || c != want {
		t.Errorf("%v %q\n%s", ok, p, c)
	}
}

func TestDesktopFileI3(t *testing.T) {
	p, c, ok := DesktopFile("i3", testList[:1])
	want := "# Written by Sengu System from ~/.config/sengu/shortcuts.tsv. Do not edit.\n" +
		`bindsym Mod4+Shift+t exec --no-startup-id "echo \"a\\b\"; ls, x"` + "\n"
	if !ok || p != ".config/i3/sengu-shortcuts.conf" || c != want {
		t.Errorf("%v %q\n%s", ok, p, c)
	}
}

func TestDesktopFileNiri(t *testing.T) {
	p, c, ok := DesktopFile("niri", testList)
	want := "// Written by Sengu System from ~/.config/sengu/shortcuts.tsv. Do not edit.\n" +
		"binds {\n" +
		`    Super+Shift+T { spawn "sh" "-c" "echo \"a\\b\"; ls, x"; }` + "\n" +
		`    Super+grave { spawn "sh" "-c" "foot"; }` + "\n" +
		`    Ctrl+Alt+Delete { spawn "sh" "-c" "lock"; }` + "\n" +
		"}\n"
	if !ok || p != ".config/niri/sengu-shortcuts.kdl" || c != want {
		t.Errorf("%v %q\n%s", ok, p, c)
	}
}

func TestDesktopFileCosmic(t *testing.T) {
	for _, f := range []string{"cosmic", "agent", ""} {
		if _, _, ok := DesktopFile(f, testList); ok {
			t.Errorf("%q must have no file", f)
		}
	}
}

func TestApplyShortcuts(t *testing.T) {
	for flavor, want := range map[string]string{"sway": "swaymsg reload", "i3": "i3-msg reload", "niri": ""} {
		home := t.TempDir()
		var calls []string
		run := func(n string, a ...string) error {
			calls = append(calls, strings.Join(append([]string{n}, a...), " "))
			return nil
		}
		if err := ApplyShortcuts(home, flavor, testList, run); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(calls, ";"); got != want {
			t.Errorf("%s: ran %q, want %q", flavor, got, want)
		}
		p, c, _ := DesktopFile(flavor, testList)
		if b, _ := os.ReadFile(filepath.Join(home, p)); string(b) != c {
			t.Errorf("%s: file %q", flavor, b)
		}
	}
	home := t.TempDir()
	err := ApplyShortcuts(home, "sway", testList, func(string, ...string) error { return errors.New("no sway") })
	if !errors.Is(err, errReload) {
		t.Errorf("err %v", err)
	}
	if _, e := os.Stat(filepath.Join(home, ".config/sway/sengu-shortcuts.conf")); e != nil {
		t.Error("file must stay")
	}
	if err := ApplyShortcuts(home, "i3", nil, func(string, ...string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(home, ".config/i3/sengu-shortcuts.conf"))
	if strings.Count(string(b), "\n") != 1 || !strings.HasPrefix(string(b), "# Written") {
		t.Errorf("empty list file: %q", b)
	}
	if err := ApplyShortcuts(home, "cosmic", testList, nil); err != nil {
		t.Errorf("cosmic: %v", err)
	}
}
