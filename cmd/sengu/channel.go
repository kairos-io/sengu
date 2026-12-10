package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/godbus/dbus/v5"
	"github.com/kairos-io/sengu/pkg/isorelease"
	"gopkg.in/yaml.v3"
)

// The update channel: Releases (the default) takes the published releases,
// Main the development builds of the main branch. An administrator sets
// it; the daemon keeps it in channelOEM. See
// docs/superpowers/specs/2026-12-10-update-channel-design.md.

// Channel is an update channel.
type Channel string

const (
	ChannelReleases Channel = "releases"
	ChannelMain     Channel = "main"
)

// channelOEM keeps the channel across reboots and upgrades, next to the
// automatic updates setting; yip ignores the sengu_channel key. A variable
// so the tests can point it into a temporary directory.
var channelOEM = "/oem/97_sengu_channel.yaml"

// errBadChannel refuses a value that is not a channel.
var errBadChannel = errors.New("the update channel is releases or main")

// channelRefused is why this system cannot take Main: the sentence of
// channelRefusal. The bus answers it as Refused.
type channelRefused string

func (e channelRefused) Error() string { return string(e) }

// channelFile is the cloud-config in channelOEM.
type channelFile struct {
	Name    string `yaml:"name"`
	Channel *struct {
		Channel string `yaml:"channel"`
	} `yaml:"sengu_channel"`
}

// loadChannel reads the setting. No file is Releases; so is a file that
// cannot be read or parsed, or names another channel, with a log line.
func loadChannel() Channel {
	b, err := os.ReadFile(channelOEM)
	if errors.Is(err, os.ErrNotExist) {
		return ChannelReleases
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sengu: the update channel is releases:", err)
		return ChannelReleases
	}
	var f channelFile
	if err := yaml.Unmarshal(b, &f); err != nil {
		fmt.Fprintf(os.Stderr, "sengu: the update channel is releases: %s: %v\n", channelOEM, err)
		return ChannelReleases
	}
	if f.Channel == nil {
		fmt.Fprintf(os.Stderr, "sengu: the update channel is releases: %s has no sengu_channel key\n", channelOEM)
		return ChannelReleases
	}
	switch c := Channel(f.Channel.Channel); c {
	case ChannelReleases, ChannelMain:
		return c
	}
	fmt.Fprintf(os.Stderr, "sengu: the update channel is releases: %s names the channel %q\n", channelOEM, f.Channel.Channel)
	return ChannelReleases
}

// renderChannelOEM is the file saveChannel writes.
func renderChannelOEM(c Channel) []byte {
	var b bytes.Buffer
	b.WriteString("# Written by sengu-updated (`sengu update channel`, Sengu System).\n")
	b.WriteString("name: \"Sengu update channel\"\n")
	b.WriteString("sengu_channel:\n")
	fmt.Fprintf(&b, "  channel: %s\n", c)
	return b.Bytes()
}

// saveChannel writes the setting: a temporary file renamed over the old
// one, as setAutoUpdate writes its own, under settingsMu (a restore
// replaces /oem).
func saveChannel(c Channel) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	if restoring {
		return errRestoring
	}
	return writeFileAs(channelOEM, string(renderChannelOEM(c)), 0o600)
}

// channelRefusal is why this system cannot take Main, or "". Trusted
// Boot has no main build, the agent takes no updates, and a system with
// no release file is not updated from here.
func channelRefusal(rel Release) string {
	switch {
	case rel.TrustedBoot:
		return "Development builds are not available with Trusted Boot."
	case rel.Flavor == flavorAgent:
		return "This system does not take updates."
	case rel.Flavor == "":
		return "This system has no Sengu release file."
	}
	return ""
}

// Channel is the update channel.
func (d *Daemon) Channel() Channel {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.channel == "" {
		return ChannelReleases
	}
	return d.channel
}

// SetChannel saves the channel and checks again, so Status says what the
// new channel offers. Main is refused where channelRefusal says why. The
// current value changes nothing. A failed check is logged, not returned:
// the channel is set, and Status carries the check's error.
func (d *Daemon) SetChannel(ctx context.Context, c Channel) error {
	switch c {
	case ChannelReleases, ChannelMain:
	default:
		return fmt.Errorf("%w, not %q", errBadChannel, string(c))
	}
	if c == ChannelMain {
		if why := channelRefusal(d.rel); why != "" {
			return channelRefused(why)
		}
	}
	if d.Channel() == c {
		return nil
	}
	if err := saveChannel(c); err != nil {
		return err
	}
	d.mu.Lock()
	d.channel = c
	d.mu.Unlock()
	if err := d.Check(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "sengu: check after the channel change to %s: %v\n", c, err)
	}
	return nil
}

// The bus methods.

// ChannelStatus is open to every caller: "channel", "available" (Main
// may be chosen), "reason" (why not, or "") and "installed_main" (the
// installed version is a development build).
func (a busAPI) ChannelStatus() (map[string]dbus.Variant, *dbus.Error) {
	done, derr := a.s.enter()
	if derr != nil {
		return nil, derr
	}
	defer done()
	why := channelRefusal(a.s.d.rel)
	return map[string]dbus.Variant{
		"channel":        dbus.MakeVariant(string(a.s.d.Channel())),
		"available":      dbus.MakeVariant(why == ""),
		"reason":         dbus.MakeVariant(why),
		"installed_main": dbus.MakeVariant(isorelease.IsMainBuild(a.s.d.rel.Version)),
	}, nil
}

// SetChannel sets the update channel: the settings action
// (administrators, never a Flatpak app). It checks again, so it takes the
// network slot as Check does.
func (a busAPI) SetChannel(sender dbus.Sender, c string) *dbus.Error {
	done, derr := a.s.enter()
	if derr != nil {
		return derr
	}
	defer done()
	if err := a.s.authorize(sender, actionSettings); err != nil {
		return err
	}
	if derr := a.s.notRestoring(); derr != nil {
		return derr
	}
	free, derr := a.s.network()
	if derr != nil {
		return derr
	}
	defer free()
	if err := a.s.d.SetChannel(context.Background(), Channel(c)); err != nil {
		fmt.Fprintf(os.Stderr, "sengu: SetChannel %q: %v\n", c, err)
		return busError(err)
	}
	return nil
}
