package main

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/key"
)

// The Keyboard shortcuts page's goldens: sway with two shortcuts of the
// user's, the Add dialog with a key the desktop uses, a saved shortcut whose
// keys the desktop uses (after a change of desktop), and COSMIC. The
// harness is page_updates_screenshot_test.go's; `go test -tags
// nox11,novulkan -run TestShortcutsScreenshots ./cmd/sengu-system/ -update`
// rewrites them.
func TestShortcutsScreenshots(t *testing.T) {
	needGPU(t)
	size := image.Pt(1100, 720)
	mine := []Shortcut{
		{Combo: "Super+Shift+t", Name: "Terminal in my projects", Command: "foot -D ~/projects"},
		{Combo: "Super+Ctrl+e", Name: "Files", Command: "flatpak run org.gnome.Nautilus"},
	}
	settle := func(u *UI) {
		u.now = func() time.Time { return updatesAutoClock }
		u.pageAt = time.Time{}
	}

	t.Run("shortcuts-sway", func(t *testing.T) {
		u, _, _, _ := shortcutsUI(t, "sway", mine)
		settle(u)
		updatesAutoCompare(t, "shortcuts-sway", updatesAutoRender(t, u, size))
	})

	t.Run("shortcuts-dialog-taken", func(t *testing.T) {
		u, p, _, _ := shortcutsUI(t, "sway", mine)
		clickPage(u, &p.add)
		waitQuestion(t, u, "Add a shortcut")
		p.form.name.Editor.SetText("Notes")
		p.form.cmd.Editor.SetText("flatpak run md.obsidian.Obsidian")
		p.form.take(key.NameReturn, key.ModSuper)
		settle(u)
		updatesAutoCompare(t, "shortcuts-dialog-taken", updatesAutoRender(t, u, size))
	})

	t.Run("shortcuts-taken", func(t *testing.T) {
		// Super+d is free on the desktop the user left; sway binds it.
		u, _, _, _ := shortcutsUI(t, "sway", []Shortcut{
			{Combo: "Super+d", Name: "Notes", Command: "flatpak run md.obsidian.Obsidian"},
			{Combo: "Super+Shift+t", Name: "Terminal in my projects", Command: "foot -D ~/projects"},
		})
		settle(u)
		updatesAutoCompare(t, "shortcuts-taken", updatesAutoRender(t, u, size))
	})

	t.Run("shortcuts-cosmic", func(t *testing.T) {
		u, _, _, _ := shortcutsUI(t, "cosmic", nil)
		settle(u)
		updatesAutoCompare(t, "shortcuts-cosmic", updatesAutoRender(t, u, size))
	})
}
