package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"gioui.org/io/key"

	"github.com/kairos-io/sengu/pkg/i18n"
)

// The Keyboard shortcuts page keeps the user's own shortcuts in
// ~/.config/sengu/shortcuts.tsv and writes one include file per desktop.
// See docs/superpowers/specs/2026-12-10-keyboard-shortcuts-design.md.

// Shortcut is one user shortcut. Combo is canonical: modifiers in the order
// Super, Ctrl, Alt, Shift, then the xkb keysym name (a letter in lower case).
type Shortcut struct{ Combo, Name, Command string }

// SheetRow is one row of the variant's shortcut sheet.
type SheetRow struct{ Section, Keys, Action string }

// Limits of the rules.
const (
	maxShortcutCount = 50
	maxNameRunes     = 80
	maxCommandBytes  = 1024
)

var (
	errNeedModifier error = nmTextError(i18n.Mark("Use at least one of Super, Ctrl or Alt."))
	errBadKey       error = nmTextError(i18n.Mark("This key cannot be used."))
	errTakenDesktop error = nmTextError(i18n.Mark("Used by the desktop."))
	errNoName       error = nmTextError(i18n.Mark("Give the shortcut a name."))
	errLongName     error = nmTextError(i18n.Mark("The name is too long."))
	errNoCommand    error = nmTextError(i18n.Mark("Type a command."))
	errLongCommand  error = nmTextError(i18n.Mark("The command is too long."))
	errMultiLine    error = nmTextError(i18n.Mark("The name and command must be one line."))
	errTooMany      error = nmTextError(i18n.Mark("You have the most shortcuts allowed (50)."))
	errReload       error = nmTextError(i18n.Mark("Saved, but the desktop did not reload the shortcuts. Log out and in, or reload the desktop."))
)

// ParseSheet reads a sheet: one row per line, SECTION, KEYS and DESCRIPTION
// separated by tabs. Lines that start with "#" and empty lines are skipped.
func ParseSheet(r io.Reader) ([]SheetRow, error) {
	var out []SheetRow
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) != 3 || strings.TrimSpace(cols[1]) == "" || strings.TrimSpace(cols[2]) == "" {
			return nil, fmt.Errorf("shortcuts line %d: want section, keys and description separated by tabs", n)
		}
		out = append(out, SheetRow{
			Section: strings.TrimSpace(cols[0]),
			Keys:    strings.TrimSpace(cols[1]),
			Action:  strings.TrimSpace(cols[2]),
		})
	}
	return out, sc.Err()
}

// modOrder is the canonical order of the modifiers.
var modOrder = []string{"Super", "Ctrl", "Alt", "Shift"}

// keyNames maps the Gio key names that are not a letter, a digit or F1-F12
// to the xkb keysym name.
var keyNames = map[key.Name]string{
	key.NameReturn:         "Return",
	key.NameEnter:          "Return",
	key.NameSpace:          "space",
	key.NameLeftArrow:      "Left",
	key.NameRightArrow:     "Right",
	key.NameUpArrow:        "Up",
	key.NameDownArrow:      "Down",
	key.NameDeleteBackward: "BackSpace",
	key.NameDeleteForward:  "Delete",
	key.NameTab:            "Tab",
	key.NameHome:           "Home",
	key.NameEnd:            "End",
	key.NamePageUp:         "Prior",
	key.NamePageDown:       "Next",
	"Print":                "Print",
	"`":                    "grave",
	"-":                    "minus",
	"=":                    "equal",
	"[":                    "bracketleft",
	"]":                    "bracketright",
	"\\":                   "backslash",
	";":                    "semicolon",
	"'":                    "apostrophe",
	",":                    "comma",
	".":                    "period",
	"/":                    "slash",
}

// keysymName is the keysym of a Gio key name, or "" when it has none.
func keysymName(name key.Name) string {
	if s, ok := keyNames[name]; ok {
		return s
	}
	s := string(name)
	switch {
	case len(s) == 1 && s[0] >= 'A' && s[0] <= 'Z':
		return strings.ToLower(s)
	case len(s) == 1 && s[0] >= '0' && s[0] <= '9':
		return s
	case len(s) >= 2 && len(s) <= 3 && s[0] == 'F':
		for _, f := range []key.Name{key.NameF1, key.NameF2, key.NameF3, key.NameF4, key.NameF5, key.NameF6,
			key.NameF7, key.NameF8, key.NameF9, key.NameF10, key.NameF11, key.NameF12} {
			if f == name {
				return s
			}
		}
	}
	return ""
}

// ComboFromKey is the canonical combo of a Gio key event. It needs at least
// one of Super, Ctrl or Alt (Shift alone does not make a shortcut).
func ComboFromKey(name key.Name, mods key.Modifiers) (string, error) {
	sym := keysymName(name)
	if sym == "" {
		return "", errBadKey
	}
	var parts []string
	if mods.Contain(key.ModSuper) {
		parts = append(parts, "Super")
	}
	if mods.Contain(key.ModCtrl) || mods.Contain(key.ModCommand) {
		parts = append(parts, "Ctrl")
	}
	if mods.Contain(key.ModAlt) {
		parts = append(parts, "Alt")
	}
	if len(parts) == 0 {
		return "", errNeedModifier
	}
	if mods.Contain(key.ModShift) {
		parts = append(parts, "Shift")
	}
	return strings.Join(append(parts, sym), "+"), nil
}

// validSym tells if sym is a keysym the page can make (keysymName's
// outputs): a lower-case letter, a digit, F1-F12 or one of keyNames. A
// hand-edited list with any other key is refused, so the desktop file never
// names a key the desktop cannot read, and "Super+T" cannot dodge the checks
// that "Super+t" meets.
func validSym(sym string) bool {
	switch {
	case len(sym) == 1 && (sym[0] >= 'a' && sym[0] <= 'z' || sym[0] >= '0' && sym[0] <= '9'):
		return true
	case len(sym) >= 2 && len(sym) <= 3 && sym[0] == 'F':
		n, err := strconv.Atoi(sym[1:])
		return err == nil && n >= 1 && n <= 12 && sym[1] != '0'
	}
	for _, v := range keyNames {
		if v == sym {
			return true
		}
	}
	return false
}

// splitCombo returns the modifiers and the key of a canonical combo, or
// ok=false when the combo is not in canonical form.
func splitCombo(combo string) (mods []string, sym string, ok bool) {
	parts := strings.Split(combo, "+")
	sym = parts[len(parts)-1]
	mods = parts[:len(parts)-1]
	if !validSym(sym) || len(mods) == 0 {
		return nil, "", false
	}
	// Canonical order, no repeats: the modifiers must be a subsequence of modOrder.
	i := 0
	for _, m := range mods {
		for i < len(modOrder) && modOrder[i] != m {
			i++
		}
		if i == len(modOrder) {
			return nil, "", false
		}
		i++
	}
	if len(mods) == 1 && mods[0] == "Shift" {
		return nil, "", false
	}
	return mods, sym, true
}

// hasMainModifier reports whether a combo names Super, Ctrl or Alt before its key.
func hasMainModifier(combo string) bool {
	parts := strings.Split(combo, "+")
	for _, m := range parts[:len(parts)-1] {
		if m == "Super" || m == "Ctrl" || m == "Alt" {
			return true
		}
	}
	return false
}

// ComboLabel is the combo as the UI shows it: "Super + Shift + T".
func ComboLabel(combo string) string {
	parts := strings.Split(combo, "+")
	if last := parts[len(parts)-1]; len(last) == 1 {
		parts[len(parts)-1] = strings.ToUpper(last)
	}
	return strings.Join(parts, " + ")
}

// validateText applies the name and command rules.
func validateText(s Shortcut) error {
	if strings.ContainsAny(s.Name, "\r\n\t") || strings.ContainsAny(s.Command, "\r\n\t") {
		return errMultiLine
	}
	name := strings.TrimSpace(s.Name)
	switch {
	case name == "":
		return errNoName
	case utf8.RuneCountInString(name) > maxNameRunes:
		return errLongName
	case strings.TrimSpace(s.Command) == "":
		return errNoCommand
	case len(s.Command) > maxCommandBytes:
		return errLongCommand
	}
	return nil
}

// CheckShortcut applies the rules to s. list is the user's shortcuts and
// self the index of s in it when it is being edited, or -1 for a new one.
// taken holds the combos the desktop binds.
func CheckShortcut(s Shortcut, list []Shortcut, self int, taken map[string]bool) error {
	if _, _, ok := splitCombo(s.Combo); !ok {
		if !hasMainModifier(s.Combo) {
			return errNeedModifier
		}
		return errBadKey
	}
	if err := validateText(s); err != nil {
		return err
	}
	if self < 0 && len(list) >= maxShortcutCount {
		return errTooMany
	}
	if taken[s.Combo] {
		return errTakenDesktop
	}
	for i, o := range list {
		if i != self && o.Combo == s.Combo {
			return errors.New(i18n.Tf("Used by your shortcut %s.", o.Name))
		}
	}
	return nil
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
			if _, _, ok := splitCombo(s.Combo); !ok {
				why = "bad key combination"
			} else if validateText(s) != nil {
				why = "bad name or command"
			} else if seen[s.Combo] {
				why = "key combination used twice"
			} else if len(out) >= maxShortcutCount {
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
			return errMultiLine
		}
		sb.WriteString(s.Combo + "\t" + s.Name + "\t" + s.Command + "\n")
	}
	return writeFileAtomic(path, []byte(sb.String()), 0o600)
}

// quoteArg escapes a string for a double-quoted word of the sway, i3 and
// niri (KDL) configs: backslash first, then the double quote.
func quoteArg(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`)
}

const desktopHeader = "Written by Sengu System from ~/.config/sengu/shortcuts.tsv. Do not edit."

// DesktopFile is the include file of the desktop: its path relative to
// $HOME and its content. ok is false on a desktop with no such file (COSMIC).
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
			mods, sym, good := splitCombo(s.Combo)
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
			fmt.Fprintf(&sb, "bindsym %s %s \"%s\"\n", strings.Join(parts, "+"), exec, quoteArg(s.Command))
		}
	case "niri":
		path = ".config/niri/sengu-shortcuts.kdl"
		sb.WriteString("// " + desktopHeader + "\n")
		if len(list) > 0 {
			sb.WriteString("binds {\n")
			for _, s := range list {
				mods, sym, good := splitCombo(s.Combo)
				if !good {
					continue
				}
				if len(sym) == 1 {
					sym = strings.ToUpper(sym)
				}
				fmt.Fprintf(&sb, "    %s { spawn \"sh\" \"-c\" \"%s\"; }\n", strings.Join(append(mods, sym), "+"), quoteArg(s.Command))
			}
			sb.WriteString("}\n")
		}
	default:
		return "", "", false
	}
	return path, sb.String(), true
}

// ApplyShortcuts writes the desktop's include file under home, then asks
// the desktop to reload. When only the reload fails the file stays and the
// error wraps errReload.
func ApplyShortcuts(home, flavor string, list []Shortcut, run func(name string, args ...string) error) error {
	path, content, ok := DesktopFile(flavor, list)
	if !ok {
		return nil
	}
	if err := writeFileAtomic(filepath.Join(home, path), []byte(content), 0o644); err != nil {
		return err
	}
	var err error
	switch flavor {
	case "sway":
		err = run("swaymsg", "reload")
	case "i3":
		err = run("i3-msg", "reload")
	}
	if err != nil {
		return fmt.Errorf("%w (%v)", errReload, err)
	}
	return nil
}
