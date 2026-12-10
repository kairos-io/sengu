package shortcuts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitCombo(t *testing.T) {
	for combo, want := range map[string]bool{
		"Super+Shift+t": true, "Ctrl+Alt+Delete": true, "Super+F12": true, "Alt+Prior": true,
		"Super+T": false, "Super+Frob": false, "Shift+a": false, "t": false, "Shift+Super+t": false,
		"Super+Super+t": false, "Super+F13": false, "Super+F0": false, "Super+Shift": false,
	} {
		if _, _, ok := SplitCombo(combo); ok != want {
			t.Errorf("SplitCombo(%q) ok = %v, want %v", combo, ok, want)
		}
	}
}

func TestCheckText(t *testing.T) {
	for _, c := range []struct {
		s    Shortcut
		want TextProblem
	}{
		{Shortcut{"Super+t", "a", "b"}, TextOK},
		{Shortcut{"Super+t", "a\tb", "c"}, TextMultiLine},
		{Shortcut{"Super+t", " ", "c"}, TextNoName},
		{Shortcut{"Super+t", strings.Repeat("é", 81), "c"}, TextLongName},
		{Shortcut{"Super+t", "a", " "}, TextNoCommand},
		{Shortcut{"Super+t", "a", strings.Repeat("x", 1025)}, TextLongCommand},
	} {
		if got := CheckText(c.s); got != c.want {
			t.Errorf("%+v: %v, want %v", c.s, got, c.want)
		}
	}
}

func TestListPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/x/cfg")
	if got := ListPath(); got != "/x/cfg/sengu/shortcuts.tsv" {
		t.Errorf("%q", got)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "/x/home")
	if got := ListPath(); got != "/x/home/.config/sengu/shortcuts.tsv" {
		t.Errorf("%q", got)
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
	if err := SaveShortcuts(p, []Shortcut{{"Super+t", "a\tb", "c"}}); !errors.Is(err, ErrMultiLine) {
		t.Errorf("a tab must be refused: %v", err)
	}
	if s, ok := Find(got, "Super+Shift+grave"); !ok || s.Name != "Odd" {
		t.Errorf("Find: %+v %v", s, ok)
	}
	if _, ok := Find(got, "Super+y"); ok {
		t.Error("Find found a combo the list does not have")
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

// testList has a command that sway's and i3's parsers would change: it
// must never reach their config.
var testList = []Shortcut{
	{"Super+Shift+t", "Odd", `notify-send "Hello world" $mod; a, b \ c`},
	{"Super+grave", "Grave", "foot"},
	{"Ctrl+Alt+Delete", "Del", "lock"},
}

func TestDesktopFileSway(t *testing.T) {
	p, c, ok := DesktopFile("sway", testList)
	want := "# Written by Sengu from ~/.config/sengu/shortcuts.tsv. Do not edit.\n" +
		"bindsym Mod4+Shift+t exec sengu shortcut run Super+Shift+t\n" +
		"bindsym Mod4+grave exec sengu shortcut run Super+grave\n" +
		"bindsym Ctrl+Mod1+Delete exec sengu shortcut run Ctrl+Alt+Delete\n"
	if !ok || p != ".config/sway/sengu-shortcuts.conf" || c != want {
		t.Errorf("%v %q\n%s", ok, p, c)
	}
}

func TestDesktopFileI3(t *testing.T) {
	p, c, ok := DesktopFile("i3", testList[:1])
	want := "# Written by Sengu from ~/.config/sengu/shortcuts.tsv. Do not edit.\n" +
		"bindsym Mod4+Shift+t exec --no-startup-id sengu shortcut run Super+Shift+t\n"
	if !ok || p != ".config/i3/sengu-shortcuts.conf" || c != want {
		t.Errorf("%v %q\n%s", ok, p, c)
	}
}

func TestDesktopFileNiri(t *testing.T) {
	p, c, ok := DesktopFile("niri", testList)
	want := "// Written by Sengu from ~/.config/sengu/shortcuts.tsv. Do not edit.\n" +
		"binds {\n" +
		`    Super+Shift+T { spawn "sengu" "shortcut" "run" "Super+Shift+t"; }` + "\n" +
		`    Super+grave { spawn "sengu" "shortcut" "run" "Super+grave"; }` + "\n" +
		`    Ctrl+Alt+Delete { spawn "sengu" "shortcut" "run" "Ctrl+Alt+Delete"; }` + "\n" +
		"}\n"
	if !ok || p != ".config/niri/sengu-shortcuts.kdl" || c != want {
		t.Errorf("%v %q\n%s", ok, p, c)
	}
}

func TestDesktopFileHoldsNoCommand(t *testing.T) {
	for _, f := range []string{"sway", "i3", "niri"} {
		_, c, _ := DesktopFile(f, testList)
		if strings.Contains(c, "notify-send") || strings.Contains(c, "$mod") {
			t.Errorf("%s: the user's command is in the desktop file:\n%s", f, c)
		}
		// Every combo is safe unquoted: [A-Za-z0-9_+] only.
		for _, l := range strings.Split(c, "\n") {
			if strings.HasPrefix(l, "bindsym ") {
				combo := l[strings.LastIndex(l, " ")+1:]
				if strings.Trim(combo, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_+") != "" {
					t.Errorf("%s: combo %q needs quoting", f, combo)
				}
			}
		}
	}
}

func TestDesktopFileCosmic(t *testing.T) {
	for _, f := range []string{"cosmic", "agent", "server", ""} {
		if _, _, ok := DesktopFile(f, testList); ok {
			t.Errorf("%q must have no file", f)
		}
	}
}

// recorder records the reload commands Sync runs.
type recorder struct {
	calls []string
	err   error
}

func (r *recorder) run(n string, a ...string) error {
	r.calls = append(r.calls, strings.Join(append([]string{n}, a...), " "))
	return r.err
}

func TestSyncWritesAndReloadsOnlyOnAChange(t *testing.T) {
	for flavor, want := range map[string]string{"sway": "swaymsg reload", "i3": "i3-msg reload", "niri": ""} {
		home := t.TempDir()
		r := &recorder{}
		changed, err := Sync(home, flavor, testList, nil, r.run)
		if err != nil || !changed {
			t.Fatalf("%s: %v %v", flavor, changed, err)
		}
		if got := strings.Join(r.calls, ";"); got != want {
			t.Errorf("%s: ran %q, want %q", flavor, got, want)
		}
		p, c, _ := DesktopFile(flavor, testList)
		if b, _ := os.ReadFile(filepath.Join(home, p)); string(b) != c {
			t.Errorf("%s: file %q", flavor, b)
		}
		// The same list again: no write, no reload.
		r.calls = nil
		fi, _ := os.Stat(filepath.Join(home, p))
		changed, err = Sync(home, flavor, testList, nil, r.run)
		if err != nil || changed || len(r.calls) != 0 {
			t.Errorf("%s: a second sync changed %v, ran %v, %v", flavor, changed, r.calls, err)
		}
		if fi2, _ := os.Stat(filepath.Join(home, p)); !os.SameFile(fi, fi2) {
			t.Errorf("%s: a second sync wrote the file", flavor)
		}
		// A stale file (a hand edit, an older Sengu) is written again.
		os.WriteFile(filepath.Join(home, p), []byte("stale\n"), 0o644)
		if changed, _ = Sync(home, flavor, testList, nil, r.run); !changed {
			t.Errorf("%s: a stale file was kept", flavor)
		}
	}
}

func TestSyncLeavesOutTakenKeys(t *testing.T) {
	home := t.TempDir()
	r := &recorder{}
	taken := map[string]bool{"Super+grave": true}
	if _, err := Sync(home, "niri", testList, taken, r.run); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(home, ".config/niri/sengu-shortcuts.kdl"))
	if strings.Contains(string(b), "Super+grave") || !strings.Contains(string(b), "Ctrl+Alt+Delete") {
		t.Errorf("file:\n%s", b)
	}
}

func TestSyncEmptyList(t *testing.T) {
	home := t.TempDir()
	r := &recorder{}
	// Nothing to bind and no file: nothing to do.
	if changed, err := Sync(home, "i3", nil, nil, r.run); changed || err != nil || len(r.calls) != 0 {
		t.Fatalf("%v %v %v", changed, err, r.calls)
	}
	// i3's start-desktop leaves an empty file: also current.
	p := filepath.Join(home, ".config/i3/sengu-shortcuts.conf")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, nil, 0o644)
	if changed, _ := Sync(home, "i3", nil, nil, r.run); changed || len(r.calls) != 0 {
		t.Fatalf("an empty file was written again: %v", r.calls)
	}
	// The last shortcut removed: the file keeps only its header.
	Sync(home, "i3", testList, nil, r.run)
	if changed, err := Sync(home, "i3", nil, nil, r.run); !changed || err != nil {
		t.Fatalf("%v %v", changed, err)
	}
	b, _ := os.ReadFile(p)
	if strings.Count(string(b), "\n") != 1 || !strings.HasPrefix(string(b), "# Written") {
		t.Errorf("empty list file: %q", b)
	}
}

func TestSyncReloadFailureKeepsTheFile(t *testing.T) {
	home := t.TempDir()
	r := &recorder{err: errors.New("no sway")}
	changed, err := Sync(home, "sway", testList, nil, r.run)
	if !changed || !errors.Is(err, ErrReload) {
		t.Errorf("%v %v", changed, err)
	}
	if _, e := os.Stat(filepath.Join(home, ".config/sway/sengu-shortcuts.conf")); e != nil {
		t.Error("file must stay")
	}
	if changed, err := Sync(home, "cosmic", testList, nil, nil); changed || err != nil {
		t.Errorf("cosmic: %v %v", changed, err)
	}
}
