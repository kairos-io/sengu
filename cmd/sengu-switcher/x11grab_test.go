//go:build !nox11

package main

import (
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"github.com/kairos-io/sengu/pkg/switcher"
)

// The real X calls, against the X server of DISPLAY (Xvfb), with keys typed
// through XTest by xdotool. CI builds without X11 and skips it; run it by
// hand with `xvfb-run go test -tags novulkan -run X11 ./cmd/sengu-switcher`.
func TestX11ConnGrabsAndReadsKeys(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("no DISPLAY")
	}
	xdotool, err := exec.LookPath("xdotool")
	if err != nil {
		t.Skip("xdotool not installed")
	}
	type_ := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(xdotool, args...).CombinedOutput(); err != nil {
			t.Fatalf("xdotool %v: %v: %s", args, err, out)
		}
	}
	x, err := openXConn(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	defer x.close()
	if busy, err := x.grab(); busy || err != nil {
		t.Fatalf("grab: busy %v, %v", busy, err)
	}
	// A second client finds the keyboard taken.
	other, err := openXConn(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	if busy, err := other.grab(); !busy || err != nil {
		t.Fatalf("second grab: busy %v, %v; want busy", busy, err)
	}
	other.close()

	if x.altDown() {
		t.Fatal("Alt down before any key")
	}
	type_("keydown", "Alt_L")
	if !x.altDown() {
		t.Fatal("Alt held but not down")
	}
	type_("key", "Tab", "grave", "Escape")
	type_("keyup", "Alt_L")

	var got []switcher.Key
	var aboveTab xKey
	deadline := time.Now().Add(5 * time.Second)
	for len(got) < 4 && time.Now().Before(deadline) {
		k, ok, err := x.next(50 * time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			continue
		}
		if k.press && k.code == xKeycodeAboveTab {
			aboveTab = k
		}
		got = append(got, xKeysOf(k)...)
	}
	want := []switcher.Key{{Code: switcher.KeyTab}, {Code: switcher.KeyAboveTab}, {Code: switcher.KeyEsc}, {Code: switcher.KeyAlt, Release: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("keys %v, want %v", got, want)
	}
	if aboveTab.state&xMod1Mask == 0 {
		t.Fatalf("the key above Tab came without Mod1: %+v", aboveTab)
	}
	if x.altDown() {
		t.Fatal("Alt down after its release")
	}
	x.ungrab()
	// Given back: the other client can take it now.
	other, err = openXConn(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	defer other.close()
	if busy, err := other.grab(); busy || err != nil {
		t.Fatalf("grab after the ungrab: busy %v, %v", busy, err)
	}
	other.ungrab()
}
