package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kairos-io/sengu/pkg/shortcuts"
)

// shortcutHome is a temporary HOME and XDG_CONFIG_HOME with list as the
// user's shortcuts.
func shortcutHome(t *testing.T, list []shortcuts.Shortcut) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if err := shortcuts.SaveShortcuts(shortcuts.ListPath(), list); err != nil {
		t.Fatal(err)
	}
	return home
}

// waitFile waits up to 5 s for path to have content.
func waitFile(t *testing.T, path string) []byte {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			// The writer may still be writing; read once more after a moment.
			time.Sleep(50 * time.Millisecond)
			b, _ = os.ReadFile(path)
			return b
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A command that sway or i3 would mangle reaches sh exactly as typed.
func TestShortcutRunPassesTheCommandByteForByte(t *testing.T) {
	const command = `notify-send "Hello world" $mod; echo a, b \ c 'd"e'`
	shortcutHome(t, []shortcuts.Shortcut{{Combo: "Super+Shift+t", Name: "Hello", Command: command}})
	dir := t.TempDir()
	out := filepath.Join(dir, "argv")
	fake := filepath.Join(dir, "sh")
	script := "#!/bin/sh\nprintf '%s\\0' \"$@\" > " + out + ".tmp && mv " + out + ".tmp " + out + "\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := shortcutShell
	shortcutShell = fake
	t.Cleanup(func() { shortcutShell = old })
	var stderr bytes.Buffer
	if code := run([]string{"shortcut", "run", "Super+Shift+t"}, nil, &stderr, &stderr); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	got := waitFile(t, out)
	if want := "-c\x00" + command + "\x00"; string(got) != want {
		t.Errorf("sh got %q, want %q", got, want)
	}
}

// The real sh runs it as a terminal would: quotes group, $mod is the
// shell's (empty) variable, not the desktop's.
func TestShortcutRunWithTheRealShell(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	command := `printf '%s|' "Hello world" "x$mod" 'a\b' > ` + out + `.tmp; mv ` + out + `.tmp ` + out
	shortcutHome(t, []shortcuts.Shortcut{{Combo: "Super+Shift+t", Name: "Hello", Command: command}})
	t.Setenv("mod", "")
	var stderr bytes.Buffer
	if code := run([]string{"shortcut", "run", "Super+Shift+t"}, nil, &stderr, &stderr); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if got := string(waitFile(t, out)); got != `Hello world|x|a\b|` {
		t.Errorf("sh printed %q", got)
	}
}

func TestShortcutRunUnknownCombo(t *testing.T) {
	shortcutHome(t, []shortcuts.Shortcut{{Combo: "Super+Shift+t", Name: "Hello", Command: "true"}})
	var stderr bytes.Buffer
	if code := run([]string{"shortcut", "run", "Super+y"}, nil, &stderr, &stderr); code != exitError {
		t.Errorf("exit %d", code)
	}
	if !strings.Contains(stderr.String(), "no shortcut Super+y") {
		t.Errorf("stderr %q", stderr.String())
	}
	// No list at all.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	stderr.Reset()
	if code := run([]string{"shortcut", "run", "Super+Shift+t"}, nil, &stderr, &stderr); code != exitError || stderr.Len() == 0 {
		t.Errorf("no list: exit %d, %q", code, stderr.String())
	}
}

func TestShortcutUsage(t *testing.T) {
	for _, args := range [][]string{{"shortcut"}, {"shortcut", "run"}, {"shortcut", "frob"}, {"shortcut", "sync", "x"}} {
		var stderr bytes.Buffer
		if code := run(args, nil, &stderr, &stderr); code != exitUsage {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if !strings.Contains(usage, "shortcut run COMBO") || !strings.Contains(usage, "shortcut sync") {
		t.Error("the usage does not name the shortcut command")
	}
}

func TestShortcutSyncFollowsTheFlavor(t *testing.T) {
	list := []shortcuts.Shortcut{{Combo: "Super+d", Name: "Notes", Command: "notes"}, {Combo: "Super+Shift+t", Name: "T", Command: "foot"}}
	bind := filepath.Join(t.TempDir(), "bindings.txt")
	if err := os.WriteFile(bind, []byte("Super+d\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var runs []string
	oldB, oldR := shortcutBindings, shortcutReload
	shortcutBindings = bind
	shortcutReload = func(n string, a ...string) error { runs = append(runs, n+" "+strings.Join(a, " ")); return nil }
	t.Cleanup(func() { shortcutBindings, shortcutReload = oldB, oldR })

	for _, f := range []string{"cosmic", "server", "agent", ""} {
		home := shortcutHome(t, list)
		if changed, err := syncShortcuts(f); changed || err != nil {
			t.Errorf("%q: %v %v", f, changed, err)
		}
		if entries, _ := os.ReadDir(filepath.Join(home, ".config")); len(entries) != 1 {
			t.Errorf("%q wrote a file: %v", f, entries)
		}
	}
	if len(runs) != 0 {
		t.Fatalf("reloaded %v", runs)
	}

	home := shortcutHome(t, list)
	if changed, err := syncShortcuts("i3"); !changed || err != nil {
		t.Fatalf("%v %v", changed, err)
	}
	b, _ := os.ReadFile(filepath.Join(home, ".config/i3/sengu-shortcuts.conf"))
	if strings.Contains(string(b), "Super+d") || !strings.Contains(string(b), "run Super+Shift+t") {
		t.Errorf("i3 file:\n%s", b)
	}
	// The next login, nothing changed: no reload.
	if changed, err := syncShortcuts("i3"); changed || err != nil {
		t.Errorf("second sync: %v %v", changed, err)
	}
	if strings.Join(runs, ",") != "i3-msg reload" {
		t.Errorf("runs %v", runs)
	}
	// A switch to niri: its own file.
	if changed, _ := syncShortcuts("niri"); !changed {
		t.Error("niri file not written")
	}
	if _, err := os.Stat(filepath.Join(home, ".config/niri/sengu-shortcuts.kdl")); err != nil {
		t.Error(err)
	}
}
