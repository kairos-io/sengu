package main

import (
	"errors"
	"strings"
	"testing"
)

// mainDaemon is okDaemon on the Main channel, its check finding latest.
func mainDaemon(latest string) *fakeDaemon {
	f := okDaemon()
	f.status = Status{Channel: string(ChannelMain), Latest: latest}
	f.info = InspectInfo{Digest: digestA, Flavor: "sway", Version: latest, GPU: gpuFull, Trusted: true}
	return f
}

func TestUpgradeFollowsMain(t *testing.T) {
	for _, installed := range []string{stamp5, "v0.2.0"} {
		setup(t, installed, "v0.2.0")
		f := mainDaemon(stamp7)
		useDaemon(t, f)
		code, out, errOut := runCLI("", "upgrade", "--yes")
		if code != exitOK {
			t.Fatalf("%s: code %d, stderr %q", installed, code, errOut)
		}
		if f.applied[0] != "ghcr.io/kairos-io/sengu:sway-main" || f.applied[1] != digestA || f.applied[2] != "" {
			t.Fatalf("%s: Apply got %v", installed, f.applied)
		}
		if !f.called("Check") || f.called("Releases") {
			t.Fatalf("%s: calls %v", installed, f.calls)
		}
		if !strings.Contains(out, "development build "+stamp7) || !strings.Contains(out, "a development build of main (trusted on the Main channel)") {
			t.Fatalf("%s: output does not name the build: %s", installed, out)
		}
	}
}

func TestUpgradeMainUpToDate(t *testing.T) {
	for _, latest := range []string{stamp5, stamp4} {
		setup(t, stamp5, "v0.2.0")
		f := mainDaemon(latest)
		useDaemon(t, f)
		code, out, _ := runCLI("", "upgrade", "--yes")
		if code != exitOK || !strings.Contains(out, "Sengu "+stamp5+" is up to date.") || f.called("Apply") {
			t.Fatalf("latest %s: code %d, out %q, calls %v", latest, code, out, f.calls)
		}
	}
}

func TestUpgradeMainMissing(t *testing.T) {
	setup(t, stamp5, "v0.2.0")
	f := mainDaemon("")
	f.status.MainMissing = true
	useDaemon(t, f)
	code, out, _ := runCLI("", "upgrade", "--yes")
	if code != exitOK || !strings.Contains(out, "No development build of Sengu is published yet") || f.called("Apply") {
		t.Fatalf("code %d, out %q, calls %v", code, out, f.calls)
	}
}

func TestUpgradeMainCheckFails(t *testing.T) {
	setup(t, stamp5, "v0.2.0")
	f := mainDaemon(stamp7)
	useDaemon(t, f)
	dialDaemon = func() (daemonClient, error) { return &failingCheck{f}, nil }
	code, _, errOut := runCLI("", "upgrade", "--yes")
	if code != exitError || !strings.Contains(errOut, "could not check for updates") || f.called("Apply") {
		t.Fatalf("code %d, stderr %q, calls %v", code, errOut, f.calls)
	}
}

// failingCheck is a fakeDaemon whose Check fails.
type failingCheck struct{ *fakeDaemon }

func (f *failingCheck) Check() error { f.rec("Check"); return errors.New("registry down") }

// On Releases a main build installed upgrades to the newest release: the
// return, said as such.
func TestUpgradeReturnsToReleases(t *testing.T) {
	setup(t, stamp9, "v0.2.0")
	f := okDaemon()
	f.status = Status{Channel: string(ChannelReleases), Latest: "v0.2.0", ReturnTo: "v0.2.0"}
	useDaemon(t, f)
	code, out, errOut := runCLI("", "upgrade", "--yes")
	if code != exitOK {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if f.applied[0] != "ghcr.io/kairos-io/sengu:sway-v0.2.0" {
		t.Fatalf("Apply got %v", f.applied)
	}
	if !strings.Contains(out, "Returning to releases: installing Sengu v0.2.0") {
		t.Fatalf("output does not say it is a return: %s", out)
	}
}
