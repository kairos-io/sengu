package main

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kairos-io/sengu/pkg/isorelease"
)

const (
	testStamp    = "main-5-20261210-3f01840"
	testOldStamp = "main-4-20261209-1a2b3c4"
	trustedWhy   = "Development builds are not available with Trusted Boot."
)

// channelUI is a Sengu System for an admin, with its own empty
// XDG_CONFIG_HOME (Developer options off) and the daemon's channel ch.
func channelUI(t *testing.T, st Status, ch ChannelInfo) (*UI, *fakeDaemon) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	u, d, _ := testUI(t, true)
	d.mu.Lock()
	d.st, d.channel = st, ch
	d.mu.Unlock()
	u.setStatus(st)
	// The window read ChannelStatus when it opened, maybe before ch was
	// set: read it again and wait for ch.
	u.loadChannel()
	eventually(t, "the channel", func() bool {
		u.mu.Lock()
		defer u.mu.Unlock()
		return u.devopts.ch.Loaded && u.devopts.ch.Info == ch
	})
	return u, d
}

// openUpdates shows the Updates page and waits for its reads.
func openUpdates(t *testing.T, u *UI) *updatesPage {
	t.Helper()
	u.show(PageUpdates)
	p := u.view(PageUpdates).(*updatesPage)
	eventually(t, "the page's reads", func() bool {
		u.mu.Lock()
		defer u.mu.Unlock()
		return u.devopts.ch.Loaded && !p.checking
	})
	return p
}

// openAbout shows the About page and waits for the channel.
func openAbout(t *testing.T, u *UI) *aboutPage {
	t.Helper()
	u.show(PageAbout)
	p := u.view(PageAbout).(*aboutPage)
	eventually(t, "the channel", func() bool {
		u.mu.Lock()
		defer u.mu.Unlock()
		return u.devopts.ch.Loaded
	})
	return p
}

func drawsAt(t *testing.T, u *UI) {
	t.Helper()
	for _, sz := range []image.Point{{1100, 720}, {700, 500}} {
		if dims := u.Layout(gtxOf(sz.X, sz.Y)); dims.Size != sz {
			t.Errorf("at %v: %v", sz, dims.Size)
		}
	}
}

func setChannelCalls(d *fakeDaemon) []string {
	var out []string
	for _, c := range d.called() {
		if strings.HasPrefix(c, "SetChannel") || strings.HasPrefix(c, "Inspect") || strings.HasPrefix(c, "Apply") {
			out = append(out, c)
		}
	}
	return out
}

func TestDeveloperOptionsFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if loadDeveloperOptions() {
		t.Fatal("on with no file")
	}
	if err := saveDeveloperOptions(true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "sengu", "system"))
	if err != nil || string(b) != "developer=on\n" {
		t.Fatalf("file %q, %v", b, err)
	}
	if !loadDeveloperOptions() {
		t.Fatal("off after saving on")
	}
	if err := saveDeveloperOptions(false); err != nil {
		t.Fatal(err)
	}
	if loadDeveloperOptions() {
		t.Fatal("on after saving off")
	}
	// Another setting in the file stays.
	if err := os.WriteFile(filepath.Join(dir, "sengu", "system"), []byte("other=1\ndeveloper=off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveDeveloperOptions(true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "sengu", "system")); string(b) != "other=1\ndeveloper=on\n" {
		t.Fatalf("file %q", b)
	}
}

func TestChannelRowHiddenByDefault(t *testing.T) {
	u, _ := channelUI(t, Status{State: StateUpToDate, Installed: "v1.0.0", Latest: "v1.0.0", Channel: "releases"},
		ChannelInfo{Channel: "releases", Available: true})
	p := openUpdates(t, u)
	if p.channelShown() {
		t.Fatal("the Channel row shows with Developer options off on Releases")
	}
	drawsAt(t, u)
	a := openAbout(t, u)
	v := a.devView()
	if v.Hidden || v.On || !v.Enabled || v.Toggle != "Turn on" {
		t.Fatalf("About's switch %+v, want off and enabled", v)
	}
	// Turning it on shows the row, with no daemon call.
	a.devToggle.Click()
	a.Update(gtxOf(1100, 720))
	if !loadDeveloperOptions() {
		t.Fatal("Turn on did not save the setting")
	}
	u.show(PageUpdates)
	if !p.channelShown() {
		t.Fatal("the Channel row is hidden with Developer options on")
	}
	drawsAt(t, u)
}

func TestChannelRowShownOnMain(t *testing.T) {
	u, _ := channelUI(t, Status{State: StateUpToDate, Installed: testStamp, Latest: testStamp, Channel: "main"},
		ChannelInfo{Channel: "main", Available: true, InstalledMain: true})
	p := openUpdates(t, u)
	if !p.channelShown() {
		t.Fatal("the Channel row is hidden on Main")
	}
	drawsAt(t, u)
	a := openAbout(t, u)
	v := a.devView()
	if v.Hidden || !v.On || v.Enabled || v.Sub != "Switch to Releases first." {
		t.Fatalf("About's switch %+v, want on, disabled, \"Switch to Releases first.\"", v)
	}
	a.devToggle.Click()
	a.Update(gtxOf(1100, 720))
	if loadDeveloperOptions() {
		t.Fatal("a disabled switch saved a setting")
	}
	drawsAt(t, u)
}

func TestPickMainConfirms(t *testing.T) {
	u, d := channelUI(t, Status{State: StateUpToDate, Installed: "v1.0.0", Latest: "v1.0.0", Channel: "releases"},
		ChannelInfo{Channel: "releases", Available: true})
	if err := saveDeveloperOptions(true); err != nil {
		t.Fatal(err)
	}
	p := openUpdates(t, u)
	if !p.channelShown() {
		t.Fatal("no Channel row")
	}
	p.chanMain.Click()
	p.Update(gtxOf(1100, 720))
	q := waitQuestion(t, u, "Use development builds?")
	want := "Development builds come from every change to Sengu's main branch. They are not tested like releases and may break. You can return to releases at any time."
	if q.body != want {
		t.Fatalf("body %q, want %q", q.body, want)
	}
	if len(q.choices) != 2 || q.choices[0].Label != "Cancel" || q.choices[1].Label != "Use development builds" {
		t.Fatalf("choices %+v", q.choices)
	}
	u.pick(q, 0)
	time.Sleep(20 * time.Millisecond)
	if c := setChannelCalls(d); len(c) != 0 {
		t.Fatalf("Cancel called %q", c)
	}
	p.chanMain.Click()
	p.Update(gtxOf(1100, 720))
	q = waitQuestion(t, u, "Use development builds?")
	u.pick(q, 1)
	eventually(t, "SetChannel main", func() bool { return contains(d.called(), "SetChannel main") })
	eventually(t, "the channel read again", func() bool {
		u.mu.Lock()
		defer u.mu.Unlock()
		return u.devopts.ch.Info.Channel == "main"
	})
	if c := setChannelCalls(d); len(c) != 1 {
		t.Fatalf("calls %q, want only SetChannel main", c)
	}
}

// A refusal (polkit) is told as the other settings rows tell theirs.
func TestPickMainNotAuthorized(t *testing.T) {
	u, d := channelUI(t, Status{State: StateUpToDate, Installed: "v1.0.0", Latest: "v1.0.0", Channel: "releases"},
		ChannelInfo{Channel: "releases", Available: true})
	d.mu.Lock()
	d.err = map[string]error{"SetChannel": errFakeNotAuthorized}
	d.mu.Unlock()
	if err := saveDeveloperOptions(true); err != nil {
		t.Fatal(err)
	}
	p := openUpdates(t, u)
	p.chanMain.Click()
	p.Update(gtxOf(1100, 720))
	u.pick(waitQuestion(t, u, "Use development builds?"), 1)
	q := waitQuestion(t, u, "Update channel")
	if q.body != "Only members of the admin group can do this." {
		t.Fatalf("body %q", q.body)
	}
}

func TestPickReleasesOnMainBuild(t *testing.T) {
	u, d := channelUI(t, Status{State: StateUpToDate, Installed: testStamp, Latest: testStamp, Channel: "main", ReturnTo: "v0.4.0"},
		ChannelInfo{Channel: "main", Available: true, InstalledMain: true})
	p := openUpdates(t, u)
	p.chanReleases.Click()
	p.Update(gtxOf(1100, 720))
	q := waitQuestion(t, u, "Return to releases?")
	if want := "This installs Sengu v0.4.0, which is older than the development build you run now. Your files and settings stay."; q.body != want {
		t.Fatalf("body %q, want %q", q.body, want)
	}
	if len(q.choices) != 2 || q.choices[0].Label != "Stay on development builds" || q.choices[1].Label != "Install v0.4.0" {
		t.Fatalf("choices %+v", q.choices)
	}
	u.pick(q, 0)
	time.Sleep(20 * time.Millisecond)
	if c := setChannelCalls(d); len(c) != 0 {
		t.Fatalf("Stay called %q", c)
	}
	p.chanReleases.Click()
	p.Update(gtxOf(1100, 720))
	u.pick(waitQuestion(t, u, "Return to releases?"), 1)
	ref, err := releaseRef(u.sys.Release, u.sys.Release.Flavor, u.sys.Release.Line(), "v0.4.0")
	if err != nil {
		t.Fatal(err)
	}
	apply := "Apply " + ref + " sha256:abc"
	eventually(t, "the install", func() bool { return contains(d.called(), apply) })
	want := []string{"SetChannel releases", "Inspect " + ref, apply}
	if c := setChannelCalls(d); strings.Join(c, "|") != strings.Join(want, "|") {
		t.Fatalf("calls %q, want %q", c, want)
	}
}

func TestReturnWithNoRelease(t *testing.T) {
	u, d := channelUI(t, Status{State: StateUpToDate, Installed: testStamp, Latest: testStamp, Channel: "main"},
		ChannelInfo{Channel: "main", Available: true, InstalledMain: true})
	d.mu.Lock()
	d.tags = nil
	d.mu.Unlock()
	p := openUpdates(t, u)
	p.chanReleases.Click()
	p.Update(gtxOf(1100, 720))
	eventually(t, "SetChannel releases", func() bool { return contains(d.called(), "SetChannel releases") })
	// Developer options is off: on Releases the Channel section is gone,
	// and the note is among the lines the page draws under the headline.
	eventually(t, "the note", func() bool {
		st, _, _ := u.status()
		return contains(p.notes(st), "No release is available to install right now.")
	})
	if p.channelShown() {
		t.Fatal("the Channel section shows on Releases with Developer options off")
	}
	if q := u.question(); q != nil {
		t.Fatalf("a question %q", q.title)
	}
	time.Sleep(20 * time.Millisecond)
	if c := setChannelCalls(d); len(c) != 1 {
		t.Fatalf("calls %q, want only SetChannel releases", c)
	}
	drawsAt(t, u)

	// A release published since: the next refresh lists it, the note goes,
	// and it does not come back when the list is empty again.
	d.mu.Lock()
	d.tags = []string{"v0.4.0"}
	d.mu.Unlock()
	p.refresh(false)
	eventually(t, "the note gone", func() bool {
		st, _, _ := u.status()
		return !contains(p.notes(st), "No release is available to install right now.")
	})
	d.mu.Lock()
	d.tags = nil
	d.mu.Unlock()
	p.refresh(false)
	eventually(t, "the empty list read", func() bool {
		u.mu.Lock()
		defer u.mu.Unlock()
		return len(p.tags) == 0 && !p.checking
	})
	if st, _, _ := u.status(); contains(p.notes(st), "No release is available to install right now.") {
		t.Fatal("the note came back")
	}
}

// The "no release" note is drawn only while its cause holds: back on Main,
// or with a release build installed, it goes.
func TestNoReleaseNoteFollowsItsCause(t *testing.T) {
	const note = "No release is available to install right now."
	u, _ := channelUI(t, Status{State: StateUpToDate, Installed: testStamp, Channel: "releases"},
		ChannelInfo{Channel: "releases", Available: true, InstalledMain: true})
	p := openUpdates(t, u)
	eventually(t, "the first refresh", func() bool {
		u.mu.Lock()
		defer u.mu.Unlock()
		return !p.checking
	})
	for _, c := range []struct {
		name string
		st   Status
		want bool
	}{
		{"releases, main build, nothing known", Status{State: StateUpToDate, Installed: testStamp, Channel: "releases"}, true},
		{"a ReturnTo", Status{State: StateUpToDate, Installed: testStamp, Channel: "releases", ReturnTo: "v0.4.0"}, false},
		{"back on Main", Status{State: StateUpToDate, Installed: testStamp, Channel: "main"}, false},
		{"a release installed", Status{State: StateUpToDate, Installed: "v0.4.0", Channel: "releases"}, false},
	} {
		u.mu.Lock()
		p.tags = nil
		p.chanNote = note
		u.mu.Unlock()
		if got := contains(p.notes(c.st), note); got != c.want {
			t.Errorf("%s: note drawn %v, want %v", c.name, got, c.want)
		}
		u.mu.Lock()
		kept := p.chanNote != ""
		u.mu.Unlock()
		if kept != c.want {
			t.Errorf("%s: note kept %v, want %v", c.name, kept, c.want)
		}
	}
	// A release tag known also ends it.
	u.mu.Lock()
	p.tags = []string{"v0.4.0"}
	p.chanNote = note
	u.mu.Unlock()
	if contains(p.notes(Status{State: StateUpToDate, Installed: testStamp, Channel: "releases"}), note) {
		t.Error("the note is drawn with a release tag known")
	}
}

func TestTrustedBootHidesPicker(t *testing.T) {
	u, _ := channelUI(t, Status{State: StateUpToDate, Installed: "v1.0.0", Latest: "v1.0.0", Channel: "releases"},
		ChannelInfo{Channel: "releases", Reason: trustedWhy})
	u.sys.Release.TrustedBoot = true
	if err := saveDeveloperOptions(true); err != nil {
		t.Fatal(err)
	}
	p := openUpdates(t, u)
	if p.channelShown() {
		t.Fatal("the Channel row shows on Trusted Boot")
	}
	a := openAbout(t, u)
	v := a.devView()
	if v.Hidden || v.Toggle != "" || v.Sub != trustedWhy {
		t.Fatalf("About's switch %+v, want no switch and %q", v, trustedWhy)
	}
	drawsAt(t, u)
}

func TestMainStatusLine(t *testing.T) {
	want := "Sengu " + testStamp + " · development build"
	if got := versionLine(testStamp); got != want {
		t.Fatalf("versionLine %q, want %q", got, want)
	}
	if got := versionLine("v1.0.0"); got != "Sengu v1.0.0" {
		t.Fatalf("versionLine of a release %q", got)
	}
	if got := headline(Status{State: StateUpToDate, Installed: testStamp, Channel: "main"}); got != want {
		t.Fatalf("headline %q, want %q", got, want)
	}
	if got := headline(Status{State: StateUpdateAvailable, Installed: testOldStamp, Latest: testStamp, Channel: "main"}); got != "A newer development build is ready: "+testStamp {
		t.Fatalf("headline of an update %q", got)
	}

	// On Main the offer is the newer stamp, never a release.
	o := OfferFor(Status{State: StateUpdateAvailable, Installed: testOldStamp, Latest: testStamp, Channel: "main"}, []string{"v0.4.0"}, isorelease.GPUFull)
	if o.Latest != testStamp || len(o.Others) != 0 || o.Return != "" {
		t.Fatalf("offer on Main %+v", o)
	}
	if o := OfferFor(Status{State: StateUpToDate, Installed: testStamp, Latest: testStamp, Channel: "main"}, nil, isorelease.GPUFull); o.Latest != "" {
		t.Fatalf("an equal stamp offered %+v", o)
	}
	// On Releases with a main build, the release is a return, not an update.
	o = OfferFor(Status{State: StateUpToDate, Installed: testStamp, Latest: "v0.4.0", Channel: "releases", ReturnTo: "v0.4.0"}, []string{"v0.4.0", "v0.3.0"}, isorelease.GPUFull)
	if o.Latest != "" || o.Return != "v0.4.0" {
		t.Fatalf("offer on Releases with a main build %+v", o)
	}

	if l := channelNotes(Status{State: StateUpToDate, Installed: "v1.0.0", Channel: "main", MainMissing: true}); len(l) != 1 || !strings.HasPrefix(l[0], "No development build is published yet") {
		t.Fatalf("notes %q", l)
	}

	// The update's install goes through the page's install path with the
	// -main image, and names the stamp.
	u, d := channelUI(t, Status{State: StateUpdateAvailable, Installed: testOldStamp, Latest: testStamp, Channel: "main"},
		ChannelInfo{Channel: "main", Available: true, InstalledMain: true})
	p := openUpdates(t, u)
	sub := p.installedLine(Status{Installed: testOldStamp})
	if !strings.Contains(sub, "Sengu "+testOldStamp+" · development build") {
		t.Fatalf("installed line %q", sub)
	}
	p.install.Click()
	p.Update(gtxOf(1100, 720))
	q := waitQuestion(t, u, want)
	if !strings.HasPrefix(q.title, "Install "+want) {
		t.Fatalf("title %q", q.title)
	}
	if !contains(d.called(), "Inspect "+u.sys.Release.MainImage()) {
		t.Fatalf("calls %q, want Inspect %s", d.called(), u.sys.Release.MainImage())
	}
	drawsAt(t, u)
}

// The daemon's ErrMainMoved, from Apply or as the failed job's detail, is
// shown in the user's language (its source text here).
func TestMainMovedIsTranslated(t *testing.T) {
	moved := "A newer development build was published. Check again."
	u, d := channelUI(t, Status{State: StateUpdateAvailable, Installed: testOldStamp, Latest: testStamp, Channel: "main"},
		ChannelInfo{Channel: "main", Available: true, InstalledMain: true})
	d.mu.Lock()
	d.err = map[string]error{"Apply": &DaemonError{Name: "Failed", Msg: moved}}
	d.mu.Unlock()
	p := openUpdates(t, u)
	p.install.Click()
	p.Update(gtxOf(1100, 720))
	u.pick(waitQuestion(t, u, "Install Sengu "+testStamp), 1)
	q := waitQuestion(t, u, "The update did not start")
	if q.body != moved {
		t.Fatalf("body %q, want %q", q.body, moved)
	}
	if got := daemonText(moved); got != moved {
		t.Fatalf("daemonText %q", got)
	}
	var j installJob
	j.Step(Status{State: StateApplying})
	if end := j.Step(Status{State: StateError, Detail: moved}); !end.Done || end.OK || end.Message != moved {
		t.Fatalf("job end %+v", end)
	}
}
