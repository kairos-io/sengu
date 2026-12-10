package main

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/key"
)

// The Keyboard shortcuts page's goldens: sway with two shortcuts of the
// user's, the Add dialog with a key the desktop uses, and COSMIC. The
// harness is page_updates_screenshot_test.go's; `go test -tags
// nox11,novulkan -run TestShortcutsScreenshots ./cmd/sengu-system/ -update`
// rewrites them.
func TestShortcutsScreenshots(t *testing.T) {
	needGPU(t)
	size := image.Pt(1100, 720)
	mine := []Shortcut{
		{"Super+Shift+t", "Terminal in my projects", "foot -D ~/projects"},
		{"Super+Ctrl+e", "Files", "flatpak run org.gnome.Nautilus"},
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

	t.Run("shortcuts-cosmic", func(t *testing.T) {
		u, _, _, _ := shortcutsUI(t, "cosmic", nil)
		settle(u)
		updatesAutoCompare(t, "shortcuts-cosmic", updatesAutoRender(t, u, size))
	})
}
