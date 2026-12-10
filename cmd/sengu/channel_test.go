package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

// channelFiles points the channel setting into a temporary directory.
func channelFiles(t *testing.T) {
	t.Helper()
	old := channelOEM
	channelOEM = filepath.Join(t.TempDir(), "oem", "97_sengu_channel.yaml")
	channelLog.SetOutput(io.Discard)
	t.Cleanup(func() { channelOEM = old; channelLog.SetOutput(os.Stderr) })
}

func writeChannelFile(t *testing.T, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(channelOEM), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(channelOEM, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadChannelDefaults(t *testing.T) {
	channelFiles(t)
	if c := loadChannel(); c != ChannelReleases {
		t.Fatalf("no file: %q", c)
	}
	for _, body := range []string{
		"sengu_channel: [not: a map\n",
		"sengu_channel:\n  channel: beta\n",
		"name: nothing\n",
	} {
		writeChannelFile(t, body)
		if c := loadChannel(); c != ChannelReleases {
			t.Errorf("%q: %q, want releases", body, c)
		}
	}
	// A file that cannot be read: a directory in its place.
	if err := os.Remove(channelOEM); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(channelOEM, 0o755); err != nil {
		t.Fatal(err)
	}
	if c := loadChannel(); c != ChannelReleases {
		t.Fatalf("unreadable: %q", c)
	}
}

func TestChannelRoundTrip(t *testing.T) {
	channelFiles(t)
	if err := saveChannel(ChannelMain); err != nil {
		t.Fatal(err)
	}
	if c := loadChannel(); c != ChannelMain {
		t.Fatalf("loaded %q, want main", c)
	}
	b, err := os.ReadFile(channelOEM)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		C struct {
			Channel string `yaml:"channel"`
		} `yaml:"sengu_channel"`
	}
	if err := yaml.Unmarshal(b, &f); err != nil {
		t.Fatalf("%v:\n%s", err, b)
	}
	if f.C.Channel != "main" {
		t.Fatalf("file %q", b)
	}
	st, err := os.Stat(channelOEM)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", st.Mode().Perm())
	}
	if err := saveChannel(ChannelReleases); err != nil {
		t.Fatal(err)
	}
	if c := loadChannel(); c != ChannelReleases {
		t.Fatalf("loaded %q, want releases", c)
	}
}

func TestChannelRefusal(t *testing.T) {
	for _, c := range []struct {
		rel  Release
		want string
	}{
		{Release{Flavor: "sway", Version: "v0.1.0", TrustedBoot: true}, "Development builds are not available with Trusted Boot."},
		{Release{Flavor: flavorAgent, Version: "v0.1.0"}, "This system does not take updates."},
		{Release{}, "This system has no Sengu release file."},
		{Release{Flavor: "server", Version: "v0.1.0"}, ""},
		{Release{Flavor: "sway", Version: "v0.1.0"}, ""},
		{Release{Flavor: "cosmic", Version: "v0.1.0", GPU: gpuVM}, ""},
	} {
		if got := channelRefusal(c.rel); got != c.want {
			t.Errorf("%+v: %q, want %q", c.rel, got, c.want)
		}
	}

	// An unmanaged daemon refuses Main with the sentence, as Refused.
	channelFiles(t)
	t.Setenv("SENGU_UPDATE_RELEASE_FILE", filepath.Join(t.TempDir(), "missing"))
	d := NewDaemon(&fakeBackend{})
	err := d.SetChannel(context.Background(), ChannelMain)
	if err == nil || err.Error() != "This system has no Sengu release file." {
		t.Fatalf("unmanaged: %v", err)
	}
	if n := errName(busError(err)); n != busInterface+".Error.Refused" {
		t.Fatalf("bus error %s, want Refused", n)
	}
	if d.Channel() != ChannelReleases {
		t.Fatalf("channel %q", d.Channel())
	}
	if _, err := os.Stat(channelOEM); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wrote the file on a refusal: %v", err)
	}
	if err := d.SetChannel(context.Background(), Channel("nightly")); err == nil {
		t.Fatal("took an unknown channel")
	}
}

func TestSetChannelRunsCheck(t *testing.T) {
	daemonEnv(t, "v0.0.5")
	channelFiles(t)
	d := NewDaemon(&fakeBackend{})
	if d.Channel() != ChannelReleases {
		t.Fatalf("start: %q", d.Channel())
	}
	var mu sync.Mutex
	checks := 0
	d.OnChange(func(s Status) {
		if s.State == StateChecking {
			mu.Lock()
			checks++
			mu.Unlock()
		}
	})
	settled := func() int {
		eventually(t, "events delivered", func() bool {
			d.mu.Lock()
			defer d.mu.Unlock()
			return !d.delivering
		})
		mu.Lock()
		defer mu.Unlock()
		return checks
	}
	if err := d.SetChannel(context.Background(), ChannelMain); err != nil {
		t.Fatal(err)
	}
	if d.Channel() != ChannelMain || loadChannel() != ChannelMain {
		t.Fatalf("channel %q, file %q", d.Channel(), loadChannel())
	}
	// The fake registry has no sway-main: no development build yet.
	if st := d.Status(); st.State != StateUpToDate || st.Latest != "" || !st.MainMissing || st.Channel != "main" {
		t.Fatalf("status after the check %+v", st)
	}
	if n := settled(); n != 1 {
		t.Fatalf("%d checks, want 1", n)
	}
	// The same value again changes nothing and checks nothing.
	if err := d.SetChannel(context.Background(), ChannelMain); err != nil {
		t.Fatal(err)
	}
	if n := settled(); n != 1 {
		t.Fatalf("%d checks after a no-op, want 1", n)
	}
	// A new daemon reads the setting back.
	if c := NewDaemon(&fakeBackend{}).Channel(); c != ChannelMain {
		t.Fatalf("new daemon: %q", c)
	}
}

func TestSetChannelPolkit(t *testing.T) {
	daemonEnv(t, "v0.0.5")
	channelFiles(t)
	if err := saveChannel(ChannelReleases); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(channelOEM)
	if err != nil {
		t.Fatal(err)
	}
	d := NewDaemon(&fakeBackend{})
	auth := &fakeAuth{allow: false}
	f := startService(t, d, auth)
	if c := f.call("SetChannel", "main"); errName(c.Err) != busInterface+".Error.NotAuthorized" {
		t.Fatalf("got %v, want NotAuthorized", c.Err)
	}
	if after, _ := os.ReadFile(channelOEM); !bytes.Equal(before, after) {
		t.Fatalf("file changed:\n%s", after)
	}
	if q := auth.questions(); len(q) != 1 || !strings.HasSuffix(q[0], " "+actionSettings) {
		t.Fatalf("asked %q, want the settings action", q)
	}
	auth.mu.Lock()
	auth.allow = true
	auth.mu.Unlock()
	if c := f.call("SetChannel", "main"); c.Err != nil {
		t.Fatal(c.Err)
	}
	if c := f.call("SetChannel", "nightly"); errName(c.Err) != busInterface+".Error.Refused" {
		t.Fatalf("nightly: %v", c.Err)
	}
	var m map[string]any
	if err := f.call("ChannelStatus").Store(&m); err != nil {
		t.Fatal(err)
	}
	if m["channel"] != "main" || m["available"] != true || m["reason"] != "" || m["installed_main"] != false {
		t.Fatalf("status %v", m)
	}
}

type fakeChannelClient struct {
	info  ChannelInfo
	calls []string
}

func (f *fakeChannelClient) ChannelStatus() (ChannelInfo, error) {
	f.calls = append(f.calls, "status")
	return f.info, nil
}
func (f *fakeChannelClient) SetChannel(c string) error {
	f.calls = append(f.calls, c)
	f.info.Channel = c
	return nil
}
func (f *fakeChannelClient) Close() {}

func TestChannelCLI(t *testing.T) {
	f := &fakeChannelClient{info: ChannelInfo{Channel: "releases", Available: false, Reason: "Development builds are not available with Trusted Boot."}}
	old := dialChannel
	dialChannel = func() (channelClient, error) { return f, nil }
	t.Cleanup(func() { dialChannel = old })

	var out, errb bytes.Buffer
	if code := run([]string{"update", "channel"}, nil, &out, &errb); code != exitOK {
		t.Fatalf("status: %d %q", code, errb.String())
	}
	want := "channel: releases\ndevelopment builds: not available (Development builds are not available with Trusted Boot.)\n"
	if out.String() != want {
		t.Fatalf("status %q, want %q", out.String(), want)
	}
	f.info.Available, f.info.Reason = true, ""
	out.Reset()
	if code := run([]string{"update", "channel", "main"}, nil, &out, &errb); code != exitOK {
		t.Fatalf("main: %d %q", code, errb.String())
	}
	out.Reset()
	if code := run([]string{"update", "channel"}, nil, &out, &errb); code != exitOK || out.String() != "channel: main\ndevelopment builds: available\n" {
		t.Fatalf("status after main: %d %q", code, out.String())
	}
	if code := run([]string{"update", "channel", "nightly"}, nil, &out, &errb); code != exitUsage {
		t.Fatalf("nightly: %d", code)
	}
	if code := run([]string{"update", "channel", "main", "extra"}, nil, &out, &errb); code != exitUsage {
		t.Fatalf("extra argument: %d", code)
	}
	if got := strings.Join(f.calls, ","); got != "status,main,status" {
		t.Fatalf("calls %s", got)
	}
}
