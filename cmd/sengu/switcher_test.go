package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fakeSwitcher struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeSwitcher) rec(m string) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, m)
	return nil
}
func (f *fakeSwitcher) Next() *dbus.Error       { return f.rec("Next") }
func (f *fakeSwitcher) Previous() *dbus.Error   { return f.rec("Previous") }
func (f *fakeSwitcher) AppWindows() *dbus.Error { return f.rec("AppWindows") }
func (f *fakeSwitcher) Hide() *dbus.Error       { return f.rec("Hide") }

// The test binary doubles as a fake sengu-switcher, as for the launcher.
const fakeSwitcherEnv = "SENGU_SWITCHER_FAKE_OUT"

type fileSwitcher struct{ out string }

func (f fileSwitcher) rec(m string) *dbus.Error {
	fh, err := os.OpenFile(f.out, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err == nil {
		fmt.Fprintln(fh, m)
		fh.Close()
	}
	return nil
}
func (f fileSwitcher) Next() *dbus.Error       { return f.rec("Next") }
func (f fileSwitcher) Previous() *dbus.Error   { return f.rec("Previous") }
func (f fileSwitcher) AppWindows() *dbus.Error { return f.rec("AppWindows") }
func (f fileSwitcher) Hide() *dbus.Error       { return f.rec("Hide") }

func init() {
	out := os.Getenv(fakeSwitcherEnv)
	if out == "" {
		return
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		os.Exit(1)
	}
	if err := conn.Export(fileSwitcher{out: out}, switcherPath, switcherIface); err != nil {
		os.Exit(1)
	}
	if _, err := conn.RequestName(switcherName, dbus.NameFlagDoNotQueue); err != nil {
		os.Exit(1)
	}
	<-conn.Context().Done()
	os.Exit(0)
}

func fakeSwitcherBin(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "calls")
	body := "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"$" + fakeSwitcherEnv + "\"\n" +
		strings.ReplaceAll(script, "$BIN", os.Args[0]) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "sengu-switcher"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	t.Setenv(fakeSwitcherEnv, out)
	return out
}

func TestSwitcherCallsMethod(t *testing.T) {
	addr := launcherEnv(t)
	conn := busConn(t, addr)
	f := &fakeSwitcher{}
	if err := conn.Export(f, switcherPath, switcherIface); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.RequestName(switcherName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	var errb bytes.Buffer
	for _, args := range [][]string{nil, {"next"}, {"previous"}, {"app-windows"}, {"hide"}} {
		if code := cmdSwitcher(args, &errb); code != exitOK {
			t.Fatalf("%v: exit %d, stderr %q", args, code, errb.String())
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if got := strings.Join(f.calls, ","); got != "Next,Next,Previous,AppWindows,Hide" {
		t.Errorf("calls = %s", got)
	}
}

func TestSwitcherStartsDaemon(t *testing.T) {
	addr := launcherEnv(t)
	out := fakeSwitcherBin(t, `exec "$BIN" -test.run='^$'`)
	var errb bytes.Buffer
	start := time.Now()
	if code := cmdSwitcher([]string{"previous"}, &errb); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, errb.String())
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %s", d)
	}
	if got := readCalls(t, out); got != "--daemon\nPrevious" {
		t.Errorf("fake got %q, want --daemon then Previous", got)
	}
	if !switcherResident.owned(busConn(t, addr)) {
		t.Fatal("the started switcher did not stay")
	}
}

func TestSwitcherHideDoesNotStart(t *testing.T) {
	launcherEnv(t)
	out := fakeSwitcherBin(t, `exec "$BIN" -test.run='^$'`)
	var errb bytes.Buffer
	if code := cmdSwitcher([]string{"hide"}, &errb); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, errb.String())
	}
	if got := readCalls(t, out); got != "" {
		t.Errorf("hide started the daemon: %q", got)
	}
}

func TestSwitcherNoSession(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")
	var errb bytes.Buffer
	if code := cmdSwitcher(nil, &errb); code != exitNoSession {
		t.Fatalf("no graphical session: exit %d, want 3", code)
	}
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/bus")
	if code := cmdSwitcher(nil, &errb); code != exitNoSession {
		t.Fatalf("no bus: exit %d, want 3", code)
	}
}

func TestSwitcherMissingBinary(t *testing.T) {
	launcherEnv(t)
	t.Setenv("PATH", t.TempDir())
	var errb bytes.Buffer
	if code := cmdSwitcher(nil, &errb); code != exitNotInstalled {
		t.Fatalf("exit %d, want 127", code)
	}
}

func TestSwitcherBadArg(t *testing.T) {
	var errb bytes.Buffer
	if code := cmdSwitcher([]string{"nope"}, &errb); code != exitUsage {
		t.Fatalf("exit %d, want %d", code, exitUsage)
	}
}
