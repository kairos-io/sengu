package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"gioui.org/io/key"

	"github.com/kairos-io/sengu/pkg/i18n"
	"github.com/kairos-io/sengu/pkg/shortcuts"
)

// The Keyboard shortcuts page's Gio side: the key capture and the rules'
// messages. The list file and the desktop's include file are
// pkg/shortcuts. See docs/superpowers/specs/2026-12-10-keyboard-shortcuts-design.md.

// Shortcut is one user shortcut; see pkg/shortcuts, which keeps the list
// and the desktop's file and which `sengu shortcut` shares.
type Shortcut = shortcuts.Shortcut

// SheetRow is one row of the variant's shortcut sheet.
type SheetRow struct{ Section, Keys, Action string }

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

// keyNames maps the Gio key names that are not a letter, a digit or F1-F12
// to the xkb keysym name; every value is in shortcuts.Keysyms.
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

// ComboLabel is the combo as the UI shows it: "Super + Shift + T".
func ComboLabel(combo string) string {
	parts := strings.Split(combo, "+")
	if last := parts[len(parts)-1]; len(last) == 1 {
		parts[len(parts)-1] = strings.ToUpper(last)
	}
	return strings.Join(parts, " + ")
}

// textErrors are the page's messages for the text rules.
var textErrors = map[shortcuts.TextProblem]error{
	shortcuts.TextMultiLine:   errMultiLine,
	shortcuts.TextNoName:      errNoName,
	shortcuts.TextLongName:    errLongName,
	shortcuts.TextNoCommand:   errNoCommand,
	shortcuts.TextLongCommand: errLongCommand,
}

// validateText applies the name and command rules.
func validateText(s Shortcut) error {
	return textErrors[shortcuts.CheckText(s)]
}

// CheckShortcut applies the rules to s. list is the user's shortcuts and
// self the index of s in it when it is being edited, or -1 for a new one.
// taken holds the combos the desktop binds.
func CheckShortcut(s Shortcut, list []Shortcut, self int, taken map[string]bool) error {
	if _, _, ok := shortcuts.SplitCombo(s.Combo); !ok {
		if !shortcuts.HasMainModifier(s.Combo) {
			return errNeedModifier
		}
		return errBadKey
	}
	if err := validateText(s); err != nil {
		return err
	}
	if self < 0 && len(list) >= shortcuts.MaxCount {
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
