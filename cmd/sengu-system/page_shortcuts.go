package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"github.com/kairos-io/sengu/pkg/guikit"
	"github.com/kairos-io/sengu/pkg/i18n"
	"github.com/kairos-io/sengu/pkg/isorelease"
	"github.com/kairos-io/sengu/pkg/shortcuts"
)

func init() { pageMakers[PageShortcuts] = func(u *UI) pageView { return newShortcutsPage(u) } }

// The Keyboard shortcuts page: the variant's sheet, searchable, and the
// user's own shortcuts (shortcuts.go) on sway, i3 and niri. COSMIC keeps
// its own editor, which the page opens. See
// docs/superpowers/specs/2026-12-10-keyboard-shortcuts-design.md.

// Where the page reads the system's files, and how it runs the desktop's
// reload; variables so the tests can replace them.
var (
	shortcutSheetPath    = "/usr/share/sengu/shortcuts.txt"
	shortcutBindingsPath = "/usr/share/sengu/bindings.txt"
	shortcutRun          = runReload
)

// runReload runs a desktop's reload command (swaymsg reload, i3-msg
// reload) for at most 10 seconds; the error carries what it printed.
func runReload(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%s: %s", name, msg)
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// shortcutsListPath is the user's list: $XDG_CONFIG_HOME/sengu/shortcuts.tsv.
func shortcutsListPath() string { return shortcuts.ListPath() }

// flavorCosmic is COSMIC's flavor: its own editor keeps the user's keys.
const flavorCosmic = "cosmic"

// shortcutsEditable says whether the user's own shortcuts can be kept on
// flavor (it has an include file).
func shortcutsEditable(flavor string) bool {
	_, _, ok := shortcuts.DesktopFile(flavor, nil)
	return ok
}

// sheetSection is one section of the sheet, in the sheet's order.
type sheetSection struct {
	Name string
	Rows []SheetRow
}

// filterSheet keeps the rows whose keys or description contain q, case
// ignored, grouped by section in the sheet's order. An empty q keeps all.
func filterSheet(rows []SheetRow, q string) []sheetSection {
	q = strings.ToLower(strings.TrimSpace(q))
	var out []sheetSection
	for _, r := range rows {
		if q != "" && !strings.Contains(strings.ToLower(r.Keys), q) && !strings.Contains(strings.ToLower(r.Action), q) {
			continue
		}
		if len(out) == 0 || out[len(out)-1].Name != r.Section {
			out = append(out, sheetSection{Name: r.Section})
		}
		out[len(out)-1].Rows = append(out[len(out)-1].Rows, r)
	}
	return out
}

// sheetKeys are the sheet's key names that are not a keysym as written.
var sheetKeys = map[string]string{
	"enter": "Return", "return": "Return", "space": "space", "backspace": "BackSpace",
	"del": "Delete", "delete": "Delete", "esc": "Escape", "escape": "Escape",
	"pgup": "Prior", "pageup": "Prior", "pgdn": "Next", "pagedown": "Next",
}

// sheetCombos are the canonical combos a sheet row's keys name, where
// they can be read: "Alt + Tab / Alt + Shift + Tab" is two; "Super +
// arrows" or "Super + 1 ... 0" none.
func sheetCombos(keys string) []string {
	var out []string
	for _, alt := range strings.Split(keys, " / ") {
		parts := strings.Split(alt, " + ")
		mods := map[string]bool{}
		for _, m := range parts[:len(parts)-1] {
			mods[strings.TrimSpace(m)] = true
		}
		k := strings.TrimSpace(parts[len(parts)-1])
		sym := sheetKeys[strings.ToLower(k)]
		if sym == "" {
			if len(k) == 1 && k[0] >= 'A' && k[0] <= 'Z' {
				sym = strings.ToLower(k)
			} else if s, ok := keyNames[key.Name(k)]; ok {
				sym = s
			} else {
				sym = k
			}
		}
		var c []string
		for _, m := range shortcuts.ModOrder {
			if mods[m] {
				c = append(c, m)
			}
		}
		out = append(out, strings.Join(append(c, sym), "+"))
	}
	return out
}

// takenMessage is why combo cannot be used when the desktop binds it: the
// sheet's description when the sheet names it.
func takenMessage(combo string, sheet []SheetRow) string {
	for _, r := range sheet {
		for _, c := range sheetCombos(r.Keys) {
			if c == combo {
				return i18n.Tf("Used by the desktop: %s", r.Action)
			}
		}
	}
	return errTakenDesktop.Error()
}

// capNames are the keysyms whose cap shows another name, as the sheet
// writes them.
var capNames = map[string]string{
	"Return": "Enter", "space": "Space", "BackSpace": "Backspace", "Prior": "PageUp", "Next": "PageDown",
	"grave": "`", "minus": "-", "equal": "=", "bracketleft": "[", "bracketright": "]", "backslash": "\\",
	"semicolon": ";", "apostrophe": "'", "comma": ",", "period": ".", "slash": "/",
}

// comboKeys is a canonical combo as the caps KeyCaps draws.
func comboKeys(combo string) []string {
	keys := strings.Split(ComboLabel(combo), " + ")
	if n, ok := capNames[keys[len(keys)-1]]; ok {
		keys[len(keys)-1] = n
	}
	return keys
}

// sheetCaps is a sheet row's keys as lines of caps for KeyCaps, as the
// Welcome flow and sengu-help draw them. Alternatives that are each a
// whole combination ("Alt + Tab / Alt + Shift + Tab") get a line each.
func sheetCaps(keys string) [][]string {
	alts := strings.Split(keys, " / ")
	whole := len(alts) > 1
	for _, a := range alts {
		whole = whole && strings.Contains(a, " + ")
	}
	if !whole {
		alts = []string{keys}
	}
	var out [][]string
	for _, a := range alts {
		var line []string
		for _, k := range strings.Split(a, " + ") {
			line = append(line, strings.TrimSpace(k))
		}
		out = append(out, line)
	}
	return out
}

// scClicks are the buttons of one of the user's shortcuts.
type scClicks struct{ change, remove widget.Clickable }

type shortcutsPage struct {
	u      *UI
	list   widget.List
	search *guikit.Field
	add    widget.Clickable
	cosmic widget.Clickable
	rows   map[string]*scClicks
	// form is the open Add or Change dialog's state, for the tests.
	form *scForm
	// syncMu keeps one write of the desktop's file at a time: the sync
	// when the page shows and a save.
	syncMu sync.Mutex

	// Guarded by u.mu.
	loaded   bool
	sheet    []SheetRow
	sheetErr string
	taken    map[string]bool
	mine     []Shortcut
	working  bool
	// note is what the last save has to say ("" for nothing); bad marks
	// it as a failure.
	note string
	bad  bool
}

func newShortcutsPage(u *UI) *shortcutsPage {
	return &shortcutsPage{u: u, search: guikit.NewField(false), rows: map[string]*scClicks{}}
}

func (p *shortcutsPage) Footer() (leading, trailing []guikit.Action) { return nil, nil }

// Shown reads the sheet, the desktop's bindings and the user's list, then
// writes the desktop's file again when it is missing or stale (a change of
// desktop, a hand edit), leaving out the shortcuts whose keys the desktop
// now uses.
func (p *shortcutsPage) Shown() {
	u := p.u
	flavor, home := u.sys.Release.Flavor, p.home()
	u.async(func() {
		var sheet []SheetRow
		sheetErr := ""
		if f, err := os.Open(shortcutSheetPath); err != nil {
			sheetErr = i18n.Tf("Could not read the list of shortcuts: %s", err)
		} else {
			sheet, err = ParseSheet(f)
			f.Close()
			if err != nil {
				sheetErr = i18n.Tf("Could not read the list of shortcuts: %s", err)
			}
		}
		taken := shortcuts.LoadTaken(shortcutBindingsPath)
		mine, warns := shortcuts.LoadShortcuts(shortcutsListPath())
		for _, w := range warns {
			log.Printf("shortcuts: %s", w)
		}
		p.syncMu.Lock()
		if _, err := shortcuts.Sync(home, flavor, mine, taken, shortcutRun); err != nil {
			log.Printf("shortcuts: %v", err)
		}
		p.syncMu.Unlock()
		u.mu.Lock()
		p.loaded, p.sheet, p.sheetErr, p.taken, p.mine = true, sheet, sheetErr, taken, mine
		u.mu.Unlock()
	})
}

// home is where the desktop's include file goes.
func (p *shortcutsPage) home() string {
	if h := p.u.hooks.Home; h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// snapshot is the guarded state, copied.
type scSnap struct {
	loaded, working, bad bool
	sheet                []SheetRow
	sheetErr, note       string
	taken                map[string]bool
	mine                 []Shortcut
}

func (p *shortcutsPage) snap() scSnap {
	u := p.u
	u.mu.Lock()
	defer u.mu.Unlock()
	return scSnap{loaded: p.loaded, working: p.working, bad: p.bad, sheet: p.sheet, sheetErr: p.sheetErr,
		note: p.note, taken: p.taken, mine: append([]Shortcut(nil), p.mine...)}
}

func (p *shortcutsPage) clicksFor(combo string) *scClicks {
	c := p.rows[combo]
	if c == nil {
		c = new(scClicks)
		p.rows[combo] = c
	}
	return c
}

func (p *shortcutsPage) Update(gtx layout.Context) {
	u := p.u
	for {
		if _, ok := p.search.Editor.Update(gtx); !ok {
			break
		}
	}
	sn := p.snap()
	flavor := u.sys.Release.Flavor
	if p.cosmic.Clicked(gtx) && flavor == flavorCosmic {
		if err := u.hooks.Start("cosmic-settings", "keyboard"); err != nil {
			u.tell(i18n.T("Keyboard shortcuts"), i18n.Tf("Could not open COSMIC Settings: %s", err))
		}
	}
	if !shortcutsEditable(flavor) || !sn.loaded {
		return
	}
	if p.add.Clicked(gtx) && !sn.working && len(sn.mine) < shortcuts.MaxCount {
		p.openForm(-1, Shortcut{})
	}
	for i, s := range sn.mine {
		c := p.clicksFor(s.Combo)
		if c.change.Clicked(gtx) && !sn.working {
			p.openForm(i, s)
		}
		if c.remove.Clicked(gtx) && !sn.working {
			p.askRemove(s)
		}
	}
}

// askRemove removes s after a confirmation.
func (p *shortcutsPage) askRemove(s Shortcut) {
	p.u.ask(i18n.Tf("Remove %s?", s.Name), i18n.Tf("%s will no longer run the command.", ComboLabel(s.Combo)),
		choice{Label: i18n.T("Cancel"), Kind: guikit.ButtonSecondary},
		choice{Label: i18n.T("Remove"), Kind: guikit.ButtonDanger, Do: func() {
			sn := p.snap()
			var list []Shortcut
			for _, o := range sn.mine {
				if o.Combo != s.Combo {
					list = append(list, o)
				}
			}
			p.save(list)
		}})
}

// save writes the list, then the desktop's file, and reloads the desktop.
func (p *shortcutsPage) save(list []Shortcut) {
	u := p.u
	u.mu.Lock()
	p.working, p.note, p.bad = true, "", false
	u.mu.Unlock()
	flavor, home := u.sys.Release.Flavor, p.home()
	u.mu.Lock()
	taken := p.taken
	u.mu.Unlock()
	u.async(func() {
		note, bad := "", false
		p.syncMu.Lock()
		defer p.syncMu.Unlock()
		if err := shortcuts.SaveShortcuts(shortcutsListPath(), list); err != nil {
			u.mu.Lock()
			p.working, p.note, p.bad = false, i18n.Tf("Could not save your shortcuts: %s", err), true
			u.mu.Unlock()
			return
		}
		var runErr error
		run := func(name string, args ...string) error {
			runErr = shortcutRun(name, args...)
			return runErr
		}
		if _, err := shortcuts.Sync(home, flavor, list, taken, run); err != nil {
			bad = true
			if errors.Is(err, shortcuts.ErrReload) && runErr != nil {
				note = i18n.Tf("Saved. The desktop did not reload its config: %s", runErr)
			} else {
				note = i18n.Tf("Saved, but the desktop's file could not be written: %s", err)
			}
		}
		u.mu.Lock()
		p.working, p.mine, p.note, p.bad = false, list, note, bad
		u.mu.Unlock()
	})
}

// scForm is the Add or Change dialog: the name, the command and the keys.
type scForm struct {
	name, cmd *guikit.Field
	// self is the index of the shortcut being changed, -1 for a new one.
	self int
	// combo is the captured combination; keyErr why the last key could
	// not be taken.
	combo, keyErr string
	box           widget.Clickable
	// capturing is true while the Keys box has the focus.
	capturing bool
	// focusBox and dropFocus are focus changes for the next frame.
	focusBox, dropFocus, focused bool
}

// modifierKeys are the key names a capture skips: it waits for the key.
var modifierKeys = map[key.Name]bool{
	key.NameShift: true, key.NameCtrl: true, key.NameAlt: true, key.NameSuper: true, key.NameCommand: true,
}

// take is a key pressed in the Keys box.
func (f *scForm) take(name key.Name, mods key.Modifiers) {
	if modifierKeys[name] {
		return
	}
	c, err := ComboFromKey(name, mods)
	if err != nil {
		f.combo, f.keyErr = "", err.Error()
		return
	}
	f.combo, f.keyErr = c, ""
}

// shortcut is what the form holds now.
func (f *scForm) shortcut() Shortcut {
	return Shortcut{Combo: f.combo, Name: strings.TrimSpace(f.name.Editor.Text()), Command: strings.TrimSpace(f.cmd.Editor.Text())}
}

// check is the form's errors: under the keys, the name and the command,
// and whether it can be saved.
func (p *shortcutsPage) check(f *scForm) (keyMsg, nameMsg, cmdMsg string, ok bool) {
	sn := p.snap()
	s := f.shortcut()
	if s.Combo == "" {
		return f.keyErr, "", "", false
	}
	// The keys alone first, so a taken key shows before the text is typed.
	if err := CheckShortcut(Shortcut{Combo: s.Combo, Name: "x", Command: "x"}, sn.mine, f.self, sn.taken); err != nil {
		if errors.Is(err, errTakenDesktop) {
			return takenMessage(s.Combo, sn.sheet), "", "", false
		}
		return err.Error(), "", "", false
	}
	err := CheckShortcut(s, sn.mine, f.self, sn.taken)
	switch {
	case err == nil:
		return "", "", "", true
	case errors.Is(err, errLongName):
		nameMsg = err.Error()
	case errors.Is(err, errLongCommand), errors.Is(err, errMultiLine):
		cmdMsg = err.Error()
	}
	return "", nameMsg, cmdMsg, false
}

// openForm opens the dialog for a new shortcut (self -1) or to change s.
func (p *shortcutsPage) openForm(self int, s Shortcut) {
	u := p.u
	f := &scForm{name: guikit.NewField(true), cmd: guikit.NewField(true), self: self, combo: s.Combo}
	f.name.Editor.SetText(s.Name)
	f.cmd.Editor.SetText(s.Command)
	p.form = f
	title := i18n.T("Add a shortcut")
	if self >= 0 {
		title = i18n.T("Change the shortcut")
	}
	var dlg *dialog
	ok := func() bool { _, _, _, ok := p.check(f); return ok }
	dlg = newDialog(title, i18n.T("The keys run the command, as a terminal would run it."), func(gtx layout.Context) layout.Dimensions {
		return p.formView(gtx, f, dlg)
	}, 1,
		choice{Label: i18n.T("Cancel"), Kind: guikit.ButtonSecondary},
		choice{Label: i18n.T("Save"), Kind: guikit.ButtonPrimary, Enabled: ok, Do: func() {
			if !ok() {
				return
			}
			sn := p.snap()
			list := append([]Shortcut(nil), sn.mine...)
			ns := f.shortcut()
			if f.self >= 0 && f.self < len(list) {
				list[f.self] = ns
			} else {
				list = append(list, ns)
			}
			p.save(list)
		}})
	dlg.esc = func() bool {
		if !f.capturing {
			return false
		}
		f.capturing, f.dropFocus = false, true
		return true
	}
	u.open(dlg)
}

// allMods are the modifiers a captured key may carry.
const allMods = key.ModCtrl | key.ModShift | key.ModAlt | key.ModSuper | key.ModCommand

// formView is the dialog's fields.
func (p *shortcutsPage) formView(gtx layout.Context, f *scForm, dlg *dialog) layout.Dimensions {
	u := p.u
	if f.name.Submitted(gtx) || f.cmd.Submitted(gtx) {
		u.pick(dlg, 1) // ignored while Save is off
	}
	if f.box.Clicked(gtx) {
		f.focusBox = true
	}
	switch {
	case !f.focused:
		f.focused = true
		gtx.Execute(focus(&f.name.Editor))
	case f.focusBox:
		f.focusBox = false
		gtx.Execute(focus(f))
	case f.dropFocus:
		f.dropFocus = false
		gtx.Execute(focus(nil))
	}
	for {
		e, ok := gtx.Event(key.FocusFilter{Target: f}, key.Filter{Focus: f, Optional: allMods})
		if !ok {
			break
		}
		switch e := e.(type) {
		case key.FocusEvent:
			f.capturing = e.Focus
		case key.Event:
			if e.State == key.Press && f.capturing {
				f.take(e.Name, e.Modifiers)
			}
		}
	}
	keyMsg, nameMsg, cmdMsg, _ := p.check(f)
	f.name.Err, f.cmd.Err = nameMsg, cmdMsg
	var c col
	c.add(func(gtx layout.Context) layout.Dimensions {
		return u.Labelled(gtx, i18n.T("Name"), f.name, i18n.T("For example: Open the file manager."), func(gtx layout.Context) layout.Dimensions {
			return u.Input(gtx, f.name, guikit.StBody, 38, "", nil)
		})
	})
	c.gap(12)
	c.add(func(gtx layout.Context) layout.Dimensions {
		return u.Labelled(gtx, i18n.T("Command"), f.cmd, i18n.T("Run with sh -c. For example: flatpak run org.gnome.Nautilus"), func(gtx layout.Context) layout.Dimensions {
			return u.Input(gtx, f.cmd, guikit.StMono, 38, "", nil)
		})
	})
	c.gap(12)
	c.add(func(gtx layout.Context) layout.Dimensions {
		pc := u.Colors()
		hint, hintCol := i18n.T("Click the box, then press the keys. Esc stops."), pc.Dim
		if keyMsg != "" {
			hint, hintCol = keyMsg, pc.Error
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return u.Label(gtx, guikit.StLabel, pc.Text2, i18n.T("Keys"))
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.keysBox(gtx, f, keyMsg != "") }),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return u.LabelLines(gtx, guikit.StTiny, hintCol, 1.4, hint)
			}),
		)
	})
	return c.layout(gtx)
}

// keysBox is the box that takes the keys: the caps of the combination, or
// a line saying what to do.
func (p *shortcutsPage) keysBox(gtx layout.Context, f *scForm, bad bool) layout.Dimensions {
	u := p.u
	pc := u.Colors()
	b := guikit.Box{Fill: pc.Field, Border: guikit.Over(pc.Field, pc.Text, 0.08), BorderWidth: 1, Radius: pc.RadiusS}
	if f.capturing {
		b.Border, b.Ring, b.RingWidth = pc.Accent, pc.FocusSoft, 3
	}
	if bad {
		b.Border = pc.Error
	}
	return f.box.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		gtx.Constraints.Min.Y = gtx.Dp(48)
		dims := b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Left: 10, Right: 12, Top: 6, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = gtx.Dp(36)
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if f.combo != "" {
						gtx.Constraints.Min = image.Point{}
						return u.KeyCaps(gtx, comboKeys(f.combo))
					}
					txt := i18n.T("Click here to set the keys")
					if f.capturing {
						txt = i18n.T("Press the keys…")
					}
					return u.Label(gtx, guikit.StBody, pc.Dim, txt)
				})
			})
		})
		defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, f)
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

func (p *shortcutsPage) Body(gtx layout.Context) layout.Dimensions {
	u := p.u
	sn := p.snap()
	flavor := u.sys.Release.Flavor
	return u.scrolled(gtx, &p.list, func(gtx layout.Context) layout.Dimensions {
		var c col
		c.add(u.Heading(i18n.T("Keyboard shortcuts"), i18n.T("The keys of this desktop, and keys of your own that run a command.")))
		c.gap(24)
		if flavor == isorelease.FlavorServer || flavor == isorelease.FlavorAgent {
			c.add(u.para(i18n.T("This edition has no desktop.")))
			return c.layout(gtx)
		}
		if !sn.loaded {
			c.add(u.dim(i18n.T("Loading…")))
			return c.layout(gtx)
		}
		switch {
		case shortcutsEditable(flavor):
			c.add(p.mineSection(sn))
			c.gap(28)
		case flavor == flavorCosmic:
			c.add(u.caps(i18n.T("Your shortcuts")))
			c.gap(10)
			c.add(u.group(u.actionRow("shortcuts:cosmic", i18n.T("COSMIC Settings keeps your own shortcuts"),
				i18n.T("Add, change and turn off keys under Keyboard, then Keyboard shortcuts."), nil,
				guikit.Action{Click: &p.cosmic, Kind: guikit.ButtonSecondary, Label: i18n.T("Open COSMIC Settings")})))
			c.gap(28)
		}
		c.add(func(gtx layout.Context) layout.Dimensions {
			return layout.Stack{Alignment: layout.W}.Layout(gtx,
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return u.Input(gtx, p.search, guikit.StBody, 42, "", nil)
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					if p.search.Editor.Len() > 0 {
						return layout.Dimensions{}
					}
					return layout.Inset{Left: 13}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return u.Label(gtx, guikit.StBody, u.Colors().Dim, i18n.T("Search the shortcuts"))
					})
				}),
			)
		})
		c.gap(20)
		if sn.sheetErr != "" {
			c.add(u.errorBox(sn.sheetErr))
			return c.layout(gtx)
		}
		secs := filterSheet(sn.sheet, p.search.Editor.Text())
		if len(secs) == 0 {
			c.add(u.dim(i18n.T("No shortcut matches.")))
		}
		for i, s := range secs {
			if i > 0 {
				c.gap(24)
			}
			c.add(u.caps(s.Name))
			c.gap(10)
			var rows []layout.Widget
			for _, r := range s.Rows {
				rows = append(rows, p.sheetRow(r))
			}
			c.add(u.group(rows...))
		}
		return c.layout(gtx)
	})
}

// sheetRow is one row of the sheet: the caps, then the description.
func (p *shortcutsPage) sheetRow(r SheetRow) layout.Widget {
	u := p.u
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		gtx.Constraints.Min.Y = 0
		capsW := min(gtx.Constraints.Max.X/2, gtx.Dp(340))
		lines := sheetCaps(r.Keys)
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = capsW, capsW
				var c col
				for i, l := range lines {
					if i > 0 {
						c.gap(6)
					}
					c.add(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = image.Point{}
						return u.KeyCaps(gtx, l)
					})
				}
				return c.layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: 16}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return u.LabelLines(gtx, guikit.StBody, u.Colors().Text, 1.4, r.Action)
			}),
		)
	}
}

// mineSection is YOUR SHORTCUTS: the user's rows, Add shortcut… and what
// the last save said.
func (p *shortcutsPage) mineSection(sn scSnap) layout.Widget {
	u := p.u
	return func(gtx layout.Context) layout.Dimensions {
		var c col
		c.add(u.section(i18n.T("Your shortcuts"), guikit.Action{Click: &p.add, Kind: guikit.ButtonSecondary,
			Label: i18n.T("Add shortcut…"), Disabled: sn.working || len(sn.mine) >= shortcuts.MaxCount}))
		c.gap(10)
		var rows []layout.Widget
		for _, s := range sn.mine {
			k := p.clicksFor(s.Combo)
			combo := s.Combo
			row := u.actionRow("shortcut:"+s.Combo, s.Name, s.Command,
				func(gtx layout.Context) layout.Dimensions { return u.KeyCaps(gtx, comboKeys(combo)) },
				guikit.Action{Click: &k.change, Kind: guikit.ButtonSecondary, Label: i18n.T("Change…"), Disabled: sn.working},
				guikit.Action{Click: &k.remove, Kind: guikit.ButtonDanger, Label: i18n.T("Remove"), Disabled: sn.working})
			if sn.taken[s.Combo] {
				row = p.takenRow(row)
			}
			rows = append(rows, row)
		}
		if len(rows) == 0 {
			rows = append(rows, u.note(i18n.T("You have no shortcuts of your own yet. Add one to run a command with a key.")))
		}
		c.add(u.group(rows...))
		if sn.working {
			c.gap(8)
			c.add(u.dim(i18n.T("Saving…")))
		} else if sn.note != "" {
			c.gap(10)
			if sn.bad {
				c.add(u.notice(sn.note))
			} else {
				c.add(u.dim(sn.note))
			}
		}
		if len(sn.mine) >= shortcuts.MaxCount {
			c.gap(8)
			c.add(u.dim(errTooMany.Error()))
		}
		return c.layout(gtx)
	}
}

// takenRow is a shortcut's row with a warning under it: the desktop now
// binds its keys (after a change of desktop), so it is not in the
// desktop's file until the user gives it other keys.
func (p *shortcutsPage) takenRow(row layout.Widget) layout.Widget {
	u := p.u
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(row),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				pc := u.Colors()
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return guikit.WarnIcon(gtx, 16, pc.Warning) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return u.LabelLines(gtx, guikit.StSmall, pc.Warning, 1.4, takenRowMessage())
					}),
				)
			}),
		)
	}
}

// takenRowMessage is the warning of a shortcut whose keys the desktop uses.
func takenRowMessage() string {
	return i18n.T("This desktop uses these keys. Change them to use this shortcut.")
}
