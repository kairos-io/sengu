package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kairos-io/sengu/pkg/isorelease"
)

// Stamps of main builds, by run number.
const (
	stamp3 = "main-3-20261201-0a1b2c3"
	stamp4 = "main-4-20261202-1a1b2c3"
	stamp5 = "main-5-20261203-2a1b2c3"
	stamp7 = "main-7-20261205-4a1b2c3"
	stamp8 = "main-8-20261206-5a1b2c3"
	stamp9 = "main-9-20261207-6a1b2c3"
)

// mainEnv is daemonEnv on the channel ch, with a fresh fake registry that
// serves sway-main labelled with remote (none when remote is ""). It returns
// the registry, so a test can move the tag, and the digest of sway-main.
func mainEnv(t *testing.T, installed string, ch Channel, remote string) (*fakeReg, string) {
	t.Helper()
	daemonEnv(t, installed)
	channelFiles(t)
	if err := saveChannel(ch); err != nil {
		t.Fatal(err)
	}
	reg := newFakeRegistry(t, false)
	dg := ""
	if remote != "" {
		dg = publishMain(t, reg, remote)
	}
	return reg, dg
}

// publishMain points sway-main at a new image stamped stamp, as CI does.
func publishMain(t *testing.T, reg *fakeReg, stamp string) string {
	t.Helper()
	return reg.image(t, "sengu", isorelease.MainTag("sway"), "amd64",
		map[string]string{labelFlavor: "sway", labelVersion: stamp, labelGPU: gpuFull}, false)
}

func checked(t *testing.T, d *Daemon) Status {
	t.Helper()
	if err := d.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	return d.Status()
}

func TestCheckMainUpdateAvailable(t *testing.T) {
	mainEnv(t, stamp5, ChannelMain, stamp7)
	st := checked(t, NewDaemon(&fakeBackend{}))
	if st.State != StateUpdateAvailable || st.Latest != stamp7 || st.Channel != "main" || st.MainMissing || st.ReturnTo != "" {
		t.Fatalf("status %+v", st)
	}
}

func TestCheckMainUpToDate(t *testing.T) {
	for _, remote := range []string{stamp5, stamp4} {
		mainEnv(t, stamp5, ChannelMain, remote)
		st := checked(t, NewDaemon(&fakeBackend{}))
		if st.State != StateUpToDate || st.Latest != remote || st.MainMissing {
			t.Fatalf("remote %s: status %+v", remote, st)
		}
	}
}

func TestCheckMainFromRelease(t *testing.T) {
	mainEnv(t, "v0.4.0", ChannelMain, stamp3)
	st := checked(t, NewDaemon(&fakeBackend{}))
	if st.State != StateUpdateAvailable || st.Latest != stamp3 {
		t.Fatalf("status %+v", st)
	}
}

func TestCheckMainMissingTag(t *testing.T) {
	mainEnv(t, stamp5, ChannelMain, "")
	st := checked(t, NewDaemon(&fakeBackend{}))
	if st.State != StateUpToDate || !st.MainMissing || st.Latest != "" || st.Detail != "" {
		t.Fatalf("status %+v", st)
	}
}

func TestCheckReleasesOnMainBuild(t *testing.T) {
	mainEnv(t, stamp9, ChannelReleases, stamp9)
	fakeGitHubReleases(t, "", `[{"tag_name":"v0.3.0"},{"tag_name":"v0.4.0"}]`)
	st := checked(t, NewDaemon(&fakeBackend{}))
	if st.State != StateUpToDate || st.ReturnTo != "v0.4.0" || st.Latest != "v0.4.0" || st.Channel != "releases" || st.MainMissing {
		t.Fatalf("status %+v", st)
	}
	// An installed release is never offered a return.
	mainEnv(t, "v0.3.0", ChannelReleases, "")
	fakeGitHubReleases(t, "", `[{"tag_name":"v0.3.0"},{"tag_name":"v0.4.0"}]`)
	st = checked(t, NewDaemon(&fakeBackend{}))
	if st.State != StateUpdateAvailable || st.ReturnTo != "" {
		t.Fatalf("release installed: %+v", st)
	}
}

func TestApplyMainMovedDigest(t *testing.T) {
	ref := ghcrRepo + ":" + isorelease.MainTag("sway")
	for _, c := range []struct {
		name string
		move func(t *testing.T, reg *fakeReg)
		want string // Latest after the Check Apply runs
	}{
		{"replaced", func(t *testing.T, reg *fakeReg) { publishMain(t, reg, stamp8) }, stamp8},
		{"deleted", func(t *testing.T, reg *fakeReg) { delete(reg.docs, "sengu/manifests/"+isorelease.MainTag("sway")) }, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			reg, reviewed := mainEnv(t, stamp5, ChannelMain, stamp7)
			b := &fakeBackend{}
			d := NewDaemon(b)
			if st := checked(t, d); st.State != StateUpdateAvailable {
				t.Fatalf("before: %+v", st)
			}
			c.move(t, reg)
			err := d.Apply(context.Background(), ref, reviewed, false)
			if !errors.Is(err, ErrMainMoved) || err.Error() != "A newer development build was published. Check again." {
				t.Fatalf("Apply: %v, want ErrMainMoved", err)
			}
			eventually(t, "a check after the refusal", func() bool {
				st := d.Status()
				return st.Latest == c.want && (st.State == StateUpdateAvailable || st.State == StateUpToDate)
			})
			d.wg.Wait()
			if n := len(b.calls()); n != 0 {
				t.Fatalf("%d installs started", n)
			}
		})
	}
}

// The reviewed digest still installs: the refusal is only for a move.
func TestApplyMainInstallsTheReviewedDigest(t *testing.T) {
	_, reviewed := mainEnv(t, stamp5, ChannelMain, stamp7)
	b := &fakeBackend{}
	d := NewDaemon(b)
	checked(t, d)
	ref := ghcrRepo + ":" + isorelease.MainTag("sway")
	if err := d.Apply(context.Background(), ref, reviewed, false); err != nil {
		t.Fatal(err)
	}
	st := waitState(t, d, StateRebootPending)
	d.wg.Wait()
	if got := b.calls(); len(got) != 1 || got[0] != "oci:"+ghcrRepo+"@"+reviewed {
		t.Fatalf("installs %v", got)
	}
	if st.Staged != stamp7 || st.Pin != "" {
		t.Fatalf("status %+v; the main tag must not pin", st)
	}
	// On Releases the same image is not trusted: advanced mode only.
	_, reviewed = mainEnv(t, stamp5, ChannelReleases, stamp7)
	d = NewDaemon(&fakeBackend{})
	if _, _, err := d.Inspect(context.Background(), ref, false); !errors.Is(err, ErrNotSengu) {
		t.Fatalf("Inspect on releases: %v, want ErrNotSengu", err)
	}
}

func TestReleaseListsNeverShowMain(t *testing.T) {
	daemonEnv(t, "v0.3.0")
	fakeGitHubReleases(t, "", `[{"tag_name":"v0.4.0"},{"tag_name":"main","prerelease":true},`+
		`{"tag_name":"`+stamp9+`"},{"tag_name":"sway-main"},{"tag_name":"v0.3.0"}]`)
	fetched, err := FetchReleases(context.Background(), "kairos-io/sengu", false)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := NewDaemon(&fakeBackend{}).Releases(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for name, list := range map[string][]Latest{"FetchReleases": fetched, "Releases": listed} {
		var tags []string
		for _, l := range list {
			tags = append(tags, l.Tag)
		}
		if got := strings.Join(tags, ","); got != "v0.4.0,v0.3.0" {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestStatusDictChannelKeys(t *testing.T) {
	in := Status{State: StateUpToDate, Channel: "main", ReturnTo: "v0.4.0", MainMissing: true}
	m := statusDict(in)
	if m["channel"].Value() != "main" || m["return_to"].Value() != "v0.4.0" || m["main_missing"].Value() != true {
		t.Fatalf("dict %v", m)
	}
	if out := statusFromDict(m); out.Channel != in.Channel || out.ReturnTo != in.ReturnTo || out.MainMissing != in.MainMissing {
		t.Fatalf("round trip %+v", out)
	}
}

// The bus SetChannel saves the channel while another check holds the
// network slot, and skips its own check.
func TestSetChannelSavedWhileACheckHoldsTheSlot(t *testing.T) {
	daemonEnv(t, "v0.0.5")
	channelFiles(t)
	d := NewDaemon(&fakeBackend{})
	f := startService(t, d, &fakeAuth{allow: true})
	arrived := blockingGitHub(t)
	checkDone := make(chan error, 1)
	go func() { checkDone <- f.call("Check").Err }()
	<-arrived
	if c := f.call("SetChannel", "main"); c.Err != nil {
		t.Fatalf("SetChannel while a check runs: %v", c.Err)
	}
	if d.Channel() != ChannelMain || loadChannel() != ChannelMain {
		t.Fatalf("channel %q, file %q", d.Channel(), loadChannel())
	}
	if err := d.Cancel(); err != nil {
		t.Fatal(err)
	}
	<-checkDone
	// The same value needs no authorization and no slot.
	auth := &fakeAuth{allow: false}
	d2 := NewDaemon(&fakeBackend{})
	f2 := startService(t, d2, auth)
	if c := f2.call("SetChannel", "main"); c.Err != nil {
		t.Fatalf("same value: %v", c.Err)
	}
	if q := auth.questions(); len(q) != 0 {
		t.Fatalf("asked %q for the same value", q)
	}
}

func TestCLIStatusOnMain(t *testing.T) {
	setup(t, stamp5, "v0.4.0")
	channelFiles(t)
	if err := saveChannel(ChannelMain); err != nil {
		t.Fatal(err)
	}
	reg := newFakeRegistry(t, false)
	publishMain(t, reg, stamp7)
	code, out, errb := runCLI("", "check")
	if code != exitUpdate || !strings.Contains(out, "Channel:    main (development builds)") || !strings.Contains(out, stamp7+" is available") {
		t.Fatalf("newer build: %d %q %q", code, out, errb)
	}
	publishMain(t, reg, stamp5)
	if code, out, _ := runCLI("", "check"); code != exitOK || !strings.Contains(out, stamp5+", you are up to date") {
		t.Fatalf("same build: %d %q", code, out)
	}
	delete(reg.docs, "sengu/manifests/sway-main")
	if code, out, _ := runCLI("", "check"); code != exitOK || !strings.Contains(out, "No development build is published yet") {
		t.Fatalf("missing: %d %q", code, out)
	}
}

func TestCLIStatusReleasesOnMainBuild(t *testing.T) {
	setup(t, stamp5, "v0.4.0")
	channelFiles(t)
	code, out, _ := runCLI("", "check")
	if code != exitOK || strings.Contains(out, "is available") || !strings.Contains(out, "sengu upgrade --version v0.4.0") {
		t.Fatalf("%d %q", code, out)
	}
}

// A pull that finds the reviewed digest gone is ErrMainMoved, not a failed
// write: no reboot-pending, no marker, and a Check offers the new build.
// Any other failure, or a "not found" while the tag still points at the
// reviewed digest, keeps the failed-install path.
func TestApplyMainPullNotFound(t *testing.T) {
	ref := ghcrRepo + ":" + isorelease.MainTag("sway")
	notFound := "Error: GET https://ghcr.io/v2/kairos-io/sengu/manifests/sha256:" + hex64 + ": MANIFEST_UNKNOWN: manifest unknown"
	// An early "not found" (a retried layer), then the pull goes on and the
	// swap happens, then a hook fails: the slot was written.
	lateFailure := []string{"pulling", notFound, "retrying", "unpacking", "moving active to passive", "running after-upgrade hook", "after-upgrade hook failed: exit status 1"}
	for _, c := range []struct {
		name  string
		lines []string
		move  bool
		moved bool
	}{
		{"manifest unknown, tag moved", []string{"pulling", notFound}, true, true},
		{"other failure, tag moved", []string{"pulling", "after-upgrade hook failed: exit status 1"}, true, false},
		{"manifest unknown, tag unchanged", []string{"pulling", notFound}, false, false},
		{"early manifest unknown, later failure, tag moved", lateFailure, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			reg, reviewed := mainEnv(t, stamp5, ChannelMain, stamp7)
			b := &fakeBackend{lines: c.lines, err: errors.New("kairos-agent upgrade: exit status 1")}
			if c.move {
				b.during = func() { publishMain(t, reg, stamp8) }
			}
			d := NewDaemon(b)
			checked(t, d)
			if err := d.Apply(context.Background(), ref, reviewed, false); err != nil {
				t.Fatal(err)
			}
			if !c.moved {
				st := waitState(t, d, StateRebootPending)
				d.wg.Wait()
				if st.Pending != pendingFailed {
					t.Fatalf("status %+v, want the failed-install path", st)
				}
				if _, ok := readRebootMarker(); !ok {
					t.Fatal("the marker is gone after a failure that may have written a slot")
				}
				return
			}
			eventually(t, "the check after the move", func() bool {
				st := d.Status()
				return st.State == StateUpdateAvailable && st.Latest == stamp8
			})
			d.wg.Wait()
			if _, ok := readRebootMarker(); ok {
				t.Fatal("the marker stayed although nothing was written")
			}
			// Nothing is pending: the new build installs at once.
			if err := d.Apply(context.Background(), ref, reg.digest(t, isorelease.MainTag("sway")), false); err != nil {
				t.Fatalf("second Apply: %v", err)
			}
			d.wg.Wait()
		})
	}
}

// digest is the digest tag points at on reg.
func (r *fakeReg) digest(t *testing.T, tag string) string {
	t.Helper()
	doc, ok := r.docs["sengu/manifests/"+tag]
	if !ok {
		t.Fatalf("no %s", tag)
	}
	return digestOf(doc.body)
}

func TestPullNotFound(t *testing.T) {
	for _, c := range []struct {
		err   string
		lines []string
		want  bool
	}{
		{"exit status 1", []string{"x", "MANIFEST_UNKNOWN: manifest unknown"}, true},
		{"GET ...: unexpected status code 404 Not Found", nil, true},
		{"exit status 1", []string{"BLOB_UNKNOWN: blob unknown to registry"}, true},
		{"exit status 1", []string{"no space left on device"}, false},
		{"exit status 1", []string{"file not found"}, false},
		// Only the last lineTailMax lines count.
		{"exit status 1", []string{"MANIFEST_UNKNOWN: manifest unknown", "a", "b", "hook failed"}, false},
		{"exit status 1", []string{"a", "b", "MANIFEST_UNKNOWN: manifest unknown", "c", "d"}, true},
	} {
		if got := pullNotFound(errors.New(c.err), c.lines); got != c.want {
			t.Errorf("%q %q: %v", c.err, c.lines, got)
		}
	}
}
