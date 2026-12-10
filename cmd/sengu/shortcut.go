package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/kairos-io/sengu/pkg/shortcuts"
)

// The user's own keyboard shortcuts (Sengu System's Keyboard shortcuts
// page, pkg/shortcuts). The desktop's include file binds each key to
// `sengu shortcut run COMBO`, so the command the user typed never passes
// through the desktop's config parser; `sengu shortcut sync` writes that
// file again for the running desktop, and the tray runs it at login.

// Variables so the tests can replace them.
var (
	shortcutShell    = "/bin/sh"
	shortcutBindings = "/usr/share/sengu/bindings.txt"
	shortcutReload   = runShortcutReload
)

const shortcutUsage = "usage: sengu shortcut run COMBO | sync"

// cmdShortcut is `sengu shortcut run COMBO` and `sengu shortcut sync`.
func cmdShortcut(args []string, stderr io.Writer) int {
	switch {
	case len(args) == 2 && args[0] == "run":
		return shortcutRunCmd(args[1], stderr)
	case len(args) == 1 && args[0] == "sync":
		rel, err := LoadRelease(releaseFile())
		if err != nil {
			fmt.Fprintf(stderr, "sengu shortcut: %v\n", err)
			return exitError
		}
		if _, err := syncShortcuts(rel.Flavor); err != nil {
			fmt.Fprintf(stderr, "sengu shortcut: %v\n", err)
			return exitError
		}
		return exitOK
	}
	fmt.Fprintln(stderr, shortcutUsage)
	return exitUsage
}

// shortcutRunCmd starts the command of the user's shortcut combo with
// `sh -c`, detached: its own session, its streams on /dev/null, not
// waited for. The command is the list's text, byte for byte.
func shortcutRunCmd(combo string, stderr io.Writer) int {
	path := shortcuts.ListPath()
	list, _ := shortcuts.LoadShortcuts(path)
	s, ok := shortcuts.Find(list, combo)
	if !ok {
		fmt.Fprintf(stderr, "sengu shortcut: no shortcut %s in %s\n", combo, path)
		return exitError
	}
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		fmt.Fprintf(stderr, "sengu shortcut: %v\n", err)
		return exitError
	}
	defer null.Close()
	cmd := exec.Command(shortcutShell, "-c", s.Command)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = null, null, null
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(stderr, "sengu shortcut: %v\n", err)
		return exitError
	}
	_ = cmd.Process.Release()
	return exitOK
}

// syncShortcuts writes the running desktop's include file again when it
// is missing or stale, and reloads the desktop only then. Desktops with
// no such file (COSMIC, the server, the agent) do nothing.
func syncShortcuts(flavor string) (bool, error) {
	switch flavor {
	case "sway", "i3", "niri":
	default:
		return false, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	list, warns := shortcuts.LoadShortcuts(shortcuts.ListPath())
	for _, w := range warns {
		log.Printf("shortcuts: %s", w)
	}
	return shortcuts.Sync(home, flavor, list, shortcuts.LoadTaken(shortcutBindings), shortcutReload)
}

// syncShortcutsAtLogin is the tray's sync, so a login after a change of
// desktop finds a file for the new one.
func syncShortcutsAtLogin(flavor string, logger *log.Logger) {
	if changed, err := syncShortcuts(flavor); err != nil {
		logger.Printf("shortcuts: %v", err)
	} else if changed {
		logger.Printf("shortcuts: wrote the %s file of your shortcuts", flavor)
	}
}

// runShortcutReload runs swaymsg reload or i3-msg reload, for at most 10
// seconds; the error carries what it printed.
func runShortcutReload(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return errors.New(name + ": " + msg)
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
