package main

import (
	"fmt"
	"io"

	"github.com/godbus/dbus/v5"
)

const (
	launcherName  = "io.kairos.SenguLauncher1"
	launcherPath  = dbus.ObjectPath("/io/kairos/SenguLauncher1")
	launcherIface = "io.kairos.SenguLauncher1"
)

var launcherResident = resident{launcherName, launcherPath, launcherIface, "sengu-launcher"}

// launcherOwned says whether someone owns the launcher's bus name.
func launcherOwned(conn *dbus.Conn) bool { return launcherResident.owned(conn) }

// cmdLauncher is `sengu launcher [toggle|show|hide]`: it asks the running
// Sengu Launcher over the session bus. When none runs (not for hide) it
// starts `sengu-launcher --daemon` detached, waits for its bus name, then
// asks it; it fails, so that sengu-menu shows its list, only when the
// binary is missing or the name never appears.
func cmdLauncher(args []string, stderr io.Writer) int {
	method := "Toggle"
	if len(args) > 1 {
		fmt.Fprintln(stderr, "usage: sengu launcher [toggle|show|hide]")
		return exitUsage
	}
	if len(args) == 1 {
		switch args[0] {
		case "toggle":
		case "show":
			method = "Show"
		case "hide":
			method = "Hide"
		default:
			fmt.Fprintln(stderr, "usage: sengu launcher [toggle|show|hide]")
			return exitUsage
		}
	}
	return launcherResident.run(method, method != "Hide", stderr)
}
