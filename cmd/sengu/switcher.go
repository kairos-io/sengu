package main

import (
	"fmt"
	"io"

	"github.com/godbus/dbus/v5"
)

const (
	switcherName  = "io.kairos.SenguSwitcher1"
	switcherPath  = dbus.ObjectPath("/io/kairos/SenguSwitcher1")
	switcherIface = "io.kairos.SenguSwitcher1"
)

var switcherResident = resident{switcherName, switcherPath, switcherIface, "sengu-switcher"}

// cmdSwitcher is `sengu switcher [next|previous|app-windows|hide]`: it
// pokes the resident Sengu Switcher over the session bus, starting
// `sengu-switcher --daemon` detached when none runs (not for hide).
func cmdSwitcher(args []string, stderr io.Writer) int {
	const usage = "usage: sengu switcher [next|previous|app-windows|hide]"
	method := "Next"
	if len(args) > 1 {
		fmt.Fprintln(stderr, usage)
		return exitUsage
	}
	if len(args) == 1 {
		switch args[0] {
		case "next":
		case "previous":
			method = "Previous"
		case "app-windows":
			method = "AppWindows"
		case "hide":
			method = "Hide"
		default:
			fmt.Fprintln(stderr, usage)
			return exitUsage
		}
	}
	return switcherResident.run(method, method != "Hide", stderr)
}
