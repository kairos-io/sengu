package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	// exitNoSession is a resident client (`sengu launcher`, `sengu
	// switcher`) without a session bus or a graphical session: callers
	// fall back to something else.
	exitNoSession = 3
	// exitNotInstalled is the shell's "command not found".
	exitNotInstalled = 127
)

// Tests shorten these.
var (
	// launcherCallTimeout bounds one call to a resident daemon, so a
	// wedged one gives the fallback at once instead of after the bus's
	// 25 s.
	launcherCallTimeout = 2 * time.Second
	// launcherStartWait is how long a daemon started here has to take
	// its bus name.
	launcherStartWait = 2 * time.Second
)

// resident is a daemon that stays up for the session, owns a bus name and
// is poked by a short-lived `sengu` subcommand.
type resident struct {
	name   string
	path   dbus.ObjectPath
	iface  string
	binary string // started as `binary --daemon`
}

// label is the daemon's short name for messages: "launcher".
func (r resident) label() string { return strings.TrimPrefix(r.binary, "sengu-") }

// call calls method on the running daemon. It never starts the daemon
// through the bus: the error is a ServiceUnknown one when nobody owns the
// name.
func (r resident) call(conn *dbus.Conn, method string) error {
	ctx, cancel := context.WithTimeout(context.Background(), launcherCallTimeout)
	defer cancel()
	obj := conn.Object(r.name, r.path)
	return obj.CallWithContext(ctx, r.iface+"."+method, dbus.FlagNoAutoStart).Err
}

// start starts `binary --daemon` in its own session with its standard
// streams on /dev/null and does not wait for it: the daemon stays
// resident for the session, and the caller must not wait on it, nor see
// its later exit. The channel gets the child's end if it comes while this
// process still runs.
func (r resident) start(path string) (<-chan error, error) {
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer null.Close()
	cmd := exec.Command(path, "--daemon")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = null, null, null
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return exited, nil
}

// owned says whether someone owns the daemon's bus name.
func (r resident) owned(conn *dbus.Conn) bool {
	var has bool
	err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, r.name).Store(&has)
	return err == nil && has
}

// wait waits up to launcherStartWait for the bus name to get an owner. It
// gives up early when the child ends without one (a crash at start).
func (r resident) wait(conn *dbus.Conn, exited <-chan error) error {
	deadline := time.After(launcherStartWait)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if r.owned(conn) {
			return nil
		}
		select {
		case err := <-exited:
			// A --daemon that found the name taken exits 0: check once
			// more before calling it a failure.
			if r.owned(conn) {
				return nil
			}
			if err == nil {
				return fmt.Errorf("%s exited without taking its bus name", r.binary)
			}
			return fmt.Errorf("%s exited: %w", r.binary, err)
		case <-deadline:
			return fmt.Errorf("%s did not take its bus name in %s", r.binary, launcherStartWait)
		case <-tick.C:
		}
	}
}

// notRunning says whether err means no daemon owns the name.
func notRunning(err error) bool {
	var derr dbus.Error
	if errors.As(err, &derr) {
		return derr.Name == "org.freedesktop.DBus.Error.ServiceUnknown" ||
			derr.Name == "org.freedesktop.DBus.Error.NameHasNoOwner"
	}
	return false
}

// run asks the running daemon over the session bus. When none runs (and
// startIfDown) it starts `binary --daemon` detached, waits for its bus
// name, then asks it. Exit codes: exitNoSession without a graphical
// session or session bus, exitNotInstalled without the binary, exitError
// for other failures.
func (r resident) run(method string, startIfDown bool, stderr io.Writer) int {
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
		fmt.Fprintln(stderr, "sengu: no graphical session")
		return exitNoSession
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		fmt.Fprintf(stderr, "sengu: no session bus: %v\n", err)
		return exitNoSession
	}
	defer conn.Close()

	err = r.call(conn, method)
	if err == nil {
		return exitOK
	}
	if !notRunning(err) {
		fmt.Fprintf(stderr, "sengu: %s: %v\n", r.label(), err)
		return exitError
	}
	if !startIfDown {
		return exitOK
	}
	path, err := exec.LookPath(r.binary)
	if err != nil {
		fmt.Fprintf(stderr, "sengu: %s is not installed\n", r.binary)
		return exitNotInstalled
	}
	exited, err := r.start(path)
	if err != nil {
		fmt.Fprintf(stderr, "sengu: cannot run %s: %v\n", path, err)
		return exitError
	}
	if err := r.wait(conn, exited); err != nil {
		fmt.Fprintf(stderr, "sengu: %v\n", err)
		return exitError
	}
	if err := r.call(conn, method); err != nil {
		fmt.Fprintf(stderr, "sengu: %s: %v\n", r.label(), err)
		return exitError
	}
	return exitOK
}
