package main

import (
	"fmt"
	"io"

	"github.com/godbus/dbus/v5"
)

const channelUsage = `Usage: sengu update channel [releases|main]

The update channel says which builds this system updates to:

  releases   the published releases (the default)
  main       development builds of Sengu's main branch

With no argument, it prints the channel and whether development builds
are available on this system. They are not available with Trusted Boot.

Only members of the admin group can change the channel.
`

// ChannelInfo is the daemon's ChannelStatus.
type ChannelInfo struct {
	Channel       string
	Available     bool
	Reason        string
	InstalledMain bool
}

// channelClient is the CLI's view of the channel half of the service.
type channelClient interface {
	ChannelStatus() (ChannelInfo, error)
	SetChannel(c string) error
	Close()
}

var dialChannel = func() (channelClient, error) { return dial() }

func (c *client) ChannelStatus() (ChannelInfo, error) {
	var m map[string]dbus.Variant
	if err := c.call("ChannelStatus", []any{&m}); err != nil {
		return ChannelInfo{}, err
	}
	return ChannelInfo{Channel: str(m, "channel"), Available: boolean(m, "available"),
		Reason: str(m, "reason"), InstalledMain: boolean(m, "installed_main")}, nil
}

func (c *client) SetChannel(ch string) error { return c.call("SetChannel", nil, ch) }

func describeChannelError(err error) string {
	err = wrapBusErr(err)
	if daemonErrName(err) == "NotAuthorized" {
		return "Only members of the admin group can change the update channel."
	}
	return describeDaemonError(err)
}

// cmdChannel is `sengu update channel`.
func cmdChannel(args []string, stdout, stderr io.Writer) int {
	set := ""
	switch {
	case len(args) == 0:
	case len(args) == 1 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help"):
		fmt.Fprint(stdout, channelUsage)
		return exitOK
	case len(args) == 1 && (args[0] == string(ChannelReleases) || args[0] == string(ChannelMain)):
		set = args[0]
	case len(args) == 1:
		fmt.Fprintf(stderr, "sengu update channel: unknown channel %q\n\n%s", args[0], channelUsage)
		return exitUsage
	default:
		fmt.Fprintf(stderr, "sengu update channel: too many arguments\n\n%s", channelUsage)
		return exitUsage
	}
	c, err := dialChannel()
	if err != nil {
		fmt.Fprintln(stderr, "sengu: The update service is not available (sengu-updated).")
		return exitError
	}
	defer c.Close()
	if set != "" {
		if err := c.SetChannel(set); err != nil {
			fmt.Fprintf(stderr, "sengu: %s\n", describeChannelError(err))
			return exitError
		}
		fmt.Fprintf(stdout, "channel: %s\n", set)
		return exitOK
	}
	st, err := c.ChannelStatus()
	if err != nil {
		fmt.Fprintf(stderr, "sengu: %s\n", describeChannelError(err))
		return exitError
	}
	fmt.Fprintf(stdout, "channel: %s\n", st.Channel)
	if st.Available {
		fmt.Fprintln(stdout, "development builds: available")
	} else {
		fmt.Fprintf(stdout, "development builds: not available (%s)\n", st.Reason)
	}
	return exitOK
}
