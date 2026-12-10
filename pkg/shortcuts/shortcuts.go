// Package shortcuts is the user's own keyboard shortcuts: the list file
// ~/.config/sengu/shortcuts.tsv and the include file of each desktop that
// binds them. Sengu System's Keyboard shortcuts page edits the list;
// `sengu shortcut run COMBO` runs one when its keys are pressed, and
// `sengu shortcut sync` writes the desktop's file again at login. Pure Go,
// so the sengu command can use it. See
// docs/superpowers/specs/2026-12-10-keyboard-shortcuts-design.md.
package shortcuts

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Shortcut is one user shortcut. Combo is canonical: modifiers in the order
// Super, Ctrl, Alt, Shift, then the xkb keysym name (a letter in lower
// case). It holds only [A-Za-z0-9_+], so it needs no quoting in a desktop
// config or a command line.
type Shortcut struct{ Combo, Name, Command string }

// Limits of the rules.
const (
	MaxCount        = 50
	MaxNameRunes    = 80
	MaxCommandBytes = 1024
)

var (
	// ErrMultiLine is a tab or a line break in a field of the list.
	ErrMultiLine = errors.New("the name and command must be one line")
	// ErrReload wraps a failed reload of the desktop after its file was
	// written.
	ErrReload = errors.New("the desktop did not reload its config")
)

// ModOrder is the canonical order of the modifiers.
var ModOrder = []string{"Super", "Ctrl", "Alt", "Shift"}

// Keysyms are the named keysyms the page can capture, besides a lower-case
// letter, a digit and F1-F12. Sengu System's Gio key table maps to these.
var Keysyms = map[string]bool{
	"Return": true, "space": true, "Left": true, "Right": true, "Up": true, "Down": true,
	"BackSpace": true, "Delete": true, "Tab": true, "Home": true, "End": true,
	"Prior": true, "Next": true, "Print": true, "grave": true, "minus": true, "equal": true,
	"bracketleft": true, "bracketright": true, "backslash": true, "semicolon": true,
	"apostrophe": true, "comma": true, "period": true, "slash": true,
}

// ValidSym tells if sym is a keysym the page can make: a lower-case
// letter, a digit, F1-F12 or one of Keysyms. A hand-edited list with any
// other key is refused, so the desktop file never names a key the desktop
// cannot read, and "Super+T" cannot dodge the checks that "Super+t" meets.
func ValidSym(sym string) bool {
	switch {
	case len(sym) == 1 && (sym[0] >= 'a' && sym[0] <= 'z' || sym[0] >= '0' && sym[0] <= '9'):
		return true
	case len(sym) >= 2 && len(sym) <= 3 && sym[0] == 'F':
		n, err := strconv.Atoi(sym[1:])
		return err == nil && n >= 1 && n <= 12 && sym[1] != '0'
	}
	return Keysyms[sym]
}

// SplitCombo returns the modifiers and the key of a canonical combo, or
// ok=false when the combo is not in canonical form.
func SplitCombo(combo string) (mods []string, sym string, ok bool) {
	parts := strings.Split(combo, "+")
	sym = parts[len(parts)-1]
	mods = parts[:len(parts)-1]
	if !ValidSym(sym) || len(mods) == 0 {
		return nil, "", false
	}
	// Canonical order, no repeats: the modifiers must be a subsequence of ModOrder.
	i := 0
	for _, m := range mods {
		for i < len(ModOrder) && ModOrder[i] != m {
			i++
		}
		if i == len(ModOrder) {
			return nil, "", false
		}
		i++
	}
	if len(mods) == 1 && mods[0] == "Shift" {
		return nil, "", false
	}
	return mods, sym, true
}

// HasMainModifier reports whether a combo names Super, Ctrl or Alt before its key.
func HasMainModifier(combo string) bool {
	parts := strings.Split(combo, "+")
	for _, m := range parts[:len(parts)-1] {
		if m == "Super" || m == "Ctrl" || m == "Alt" {
			return true
		}
	}
	return false
}

// TextProblem is the first rule a shortcut's name or command breaks.
type TextProblem int

const (
	TextOK TextProblem = iota
	TextMultiLine
	TextNoName
	TextLongName
	TextNoCommand
	TextLongCommand
)

// CheckText applies the name and command rules.
func CheckText(s Shortcut) TextProblem {
	if strings.ContainsAny(s.Name, "\r\n\t") || strings.ContainsAny(s.Command, "\r\n\t") {
		return TextMultiLine
	}
	name := strings.TrimSpace(s.Name)
	switch {
	case name == "":
		return TextNoName
	case utf8.RuneCountInString(name) > MaxNameRunes:
		return TextLongName
	case strings.TrimSpace(s.Command) == "":
		return TextNoCommand
	case len(s.Command) > MaxCommandBytes:
		return TextLongCommand
	}
	return TextOK
}

// ListPath is the user's list: $XDG_CONFIG_HOME/sengu/shortcuts.tsv, or
// ~/.config when XDG_CONFIG_HOME is not set.
func ListPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "sengu", "shortcuts.tsv")
}

// LoadTaken reads bindings.txt, one combo per line, "#" lines skipped. A
// missing or unreadable file is an empty set.
func LoadTaken(path string) map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			out[l] = true
		}
	}
	return out
}

// LoadShortcuts reads the list file. Lines that are not valid (wrong shape,
// a bad combo, a text rule broken, a repeated combo, past the limit) are
// skipped with a warning, so a hand-edited file never breaks the page or the
// desktop file. A missing file is an empty list.
func LoadShortcuts(path string) ([]Shortcut, []string) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []string{err.Error()}
	}
	var out []Shortcut
	var warns []string
	seen := map[string]bool{}
	for i, line := range strings.Split(string(b), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		var why string
		switch {
		case len(cols) != 3:
			why = "want a combo, a name and a command separated by tabs"
		default:
			s := Shortcut{cols[0], cols[1], cols[2]}
			if _, _, ok := SplitCombo(s.Combo); !ok {
				why = "bad key combination"
			} else if CheckText(s) != TextOK {
				why = "bad name or command"
			} else if seen[s.Combo] {
				why = "key combination used twice"
			} else if len(out) >= MaxCount {
				why = "too many shortcuts"
			} else {
				seen[s.Combo] = true
				out = append(out, s)
				continue
			}
		}
		warns = append(warns, fmt.Sprintf("%s line %d: %s", path, i+1, why))
	}
	return out, warns
}

// Find is the shortcut of list whose combo is combo.
func Find(list []Shortcut, combo string) (Shortcut, bool) {
	for _, s := range list {
		if s.Combo == combo {
			return s, true
		}
	}
	return Shortcut{}, false
}

// writeFileAtomic writes to a temp file in the target's directory and
// renames it over the target.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SaveShortcuts writes the list file (mode 0600) through a temp file.
func SaveShortcuts(path string, list []Shortcut) error {
	var sb strings.Builder
	for _, s := range list {
		if strings.ContainsAny(s.Combo+s.Name+s.Command, "\r\n\t") {
			return ErrMultiLine
		}
		sb.WriteString(s.Combo + "\t" + s.Name + "\t" + s.Command + "\n")
	}
	return writeFileAtomic(path, []byte(sb.String()), 0o600)
}

const desktopHeader = "Written by Sengu from ~/.config/sengu/shortcuts.tsv. Do not edit."

// DesktopFile is the include file of the desktop: its path relative to
// $HOME and its content. ok is false on a desktop with no such file
// (COSMIC). Each key runs `sengu shortcut run COMBO`, which reads the
// command from the list, so the user's text never passes through the
// desktop's config parser: sway and i3 unescape and split an exec's
// string twice and expand their $variables in it.
func DesktopFile(flavor string, list []Shortcut) (path string, content string, ok bool) {
	var sb strings.Builder
	switch flavor {
	case "sway", "i3":
		sb.WriteString("# " + desktopHeader + "\n")
		exec := "exec"
		path = ".config/sway/sengu-shortcuts.conf"
		if flavor == "i3" {
			exec = "exec --no-startup-id"
			path = ".config/i3/sengu-shortcuts.conf"
		}
		for _, s := range list {
			mods, sym, good := SplitCombo(s.Combo)
			if !good {
				continue
			}
			var parts []string
			for _, m := range mods {
				switch m {
				case "Super":
					m = "Mod4"
				case "Alt":
					m = "Mod1"
				}
				parts = append(parts, m)
			}
			parts = append(parts, sym)
			fmt.Fprintf(&sb, "bindsym %s %s sengu shortcut run %s\n", strings.Join(parts, "+"), exec, s.Combo)
		}
	case "niri":
		path = ".config/niri/sengu-shortcuts.kdl"
		sb.WriteString("// " + desktopHeader + "\n")
		if len(list) > 0 {
			sb.WriteString("binds {\n")
			for _, s := range list {
				mods, sym, good := SplitCombo(s.Combo)
				if !good {
					continue
				}
				if len(sym) == 1 {
					sym = strings.ToUpper(sym)
				}
				fmt.Fprintf(&sb, "    %s { spawn \"sengu\" \"shortcut\" \"run\" \"%s\"; }\n", strings.Join(append(mods, sym), "+"), s.Combo)
			}
			sb.WriteString("}\n")
		}
	default:
		return "", "", false
	}
	return path, sb.String(), true
}

// Sync makes the desktop's include file under home bind the shortcuts of
// list whose combo is not in taken (the desktop's own keys, which a
// shortcut must never override; after a change of desktop a saved shortcut
// can name one). It writes the file only when its content differs from
// what is on disk, and only then asks the desktop to reload (sway, i3;
// niri watches the file). With nothing to bind, a missing or empty file
// counts as current. changed says whether the file was written. When only
// the reload fails the file stays and the error wraps ErrReload.
func Sync(home, flavor string, list []Shortcut, taken map[string]bool, run func(name string, args ...string) error) (changed bool, err error) {
	var keep []Shortcut
	for _, s := range list {
		if !taken[s.Combo] {
			keep = append(keep, s)
		}
	}
	rel, content, ok := DesktopFile(flavor, keep)
	if !ok {
		return false, nil
	}
	path := filepath.Join(home, rel)
	old, rerr := os.ReadFile(path)
	if rerr == nil && bytes.Equal(old, []byte(content)) {
		return false, nil
	}
	if len(keep) == 0 && (os.IsNotExist(rerr) || rerr == nil && len(old) == 0) {
		return false, nil
	}
	if err := writeFileAtomic(path, []byte(content), 0o644); err != nil {
		return false, err
	}
	switch flavor {
	case "sway":
		err = run("swaymsg", "reload")
	case "i3":
		err = run("i3-msg", "reload")
	}
	if err != nil {
		return true, fmt.Errorf("%w (%v)", ErrReload, err)
	}
	return true, nil
}
