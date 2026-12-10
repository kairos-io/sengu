package main

// Developer options: a per-user switch on the About page that shows the
// update channel picker on the Updates page (page_updates_channel.go). It
// needs no password and changes nothing on the system: it is the line
// `developer=on` in Sengu System's own settings file,
// $XDG_CONFIG_HOME/sengu/system (no file, or no such line, is off).

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/kairos-io/sengu/pkg/i18n"
)

const developerKey = "developer"

// systemSettingsPath is Sengu System's per-user settings file.
func systemSettingsPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "sengu", "system")
}

// loadDeveloperOptions says whether the user turned Developer options on.
func loadDeveloperOptions() bool {
	b, err := os.ReadFile(systemSettingsPath())
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok && k == developerKey {
			return strings.TrimSpace(v) == "on"
		}
	}
	return false
}

// saveDeveloperOptions writes the setting, keeping the file's other lines.
func saveDeveloperOptions(on bool) error {
	path := systemSettingsPath()
	var lines []string
	if b, err := os.ReadFile(path); err == nil {
		for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
			if k, _, _ := strings.Cut(strings.TrimSpace(l), "="); l == "" || k == developerKey {
				continue
			}
			lines = append(lines, l)
		}
	}
	if on {
		lines = append(lines, developerKey+"=on")
	}
	if len(lines) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// channelInput is the daemon's ChannelStatus as the pages read it.
type channelInput struct {
	Loaded bool
	Err    string
	Info   ChannelInfo
}

// devState is what the About and Updates pages share, under u.mu: the
// switch and the daemon's channel.
type devState struct {
	on bool
	ch channelInput
	// chSeq numbers the ChannelStatus reads: only the newest is kept.
	chSeq int
}

// channelOf is the channel now: the status' (it follows every change),
// else ChannelStatus', else releases.
func channelOf(st Status, in channelInput) string {
	switch {
	case st.Channel != "":
		return st.Channel
	case in.Info.Channel != "":
		return in.Info.Channel
	}
	return channelReleases
}

// channelRowShown: the Updates page's Channel row shows on Main always, so a
// Main system always shows its channel, and with Developer options on where
// Main may be chosen.
func channelRowShown(dev bool, in channelInput, st Status) bool {
	if channelOf(st, in) == channelMain {
		return true
	}
	return dev && in.Loaded && in.Err == "" && in.Info.Available
}

// devOptionsView is the About page's Developer options row.
type devOptionsView struct {
	// Hidden: the daemon says nothing about channels (an old daemon, or
	// none).
	Hidden      bool
	On, Enabled bool
	Sub, Toggle string
}

func devOptionsViewOf(dev bool, in channelInput, st Status, trustedBoot bool) devOptionsView {
	if !in.Loaded || in.Err != "" {
		return devOptionsView{Hidden: true}
	}
	if channelOf(st, in) == channelMain {
		return devOptionsView{On: true, Sub: i18n.T("Switch to Releases first."), Toggle: i18n.T("Turn off")}
	}
	if !in.Info.Available {
		if trustedBoot {
			return devOptionsView{Sub: i18n.T("Development builds are not available with Trusted Boot.")}
		}
		if in.Info.Reason != "" {
			return devOptionsView{Sub: in.Info.Reason}
		}
		return devOptionsView{Sub: i18n.T("Development builds are not available on this system.")}
	}
	v := devOptionsView{On: dev, Enabled: true}
	if dev {
		v.Sub = i18n.T("On. The Updates page shows the update channel, where you can choose development builds.")
		v.Toggle = i18n.T("Turn off")
	} else {
		v.Sub = i18n.T("Off. Turn it on to choose development builds on the Updates page.")
		v.Toggle = i18n.T("Turn on")
	}
	return v
}

// loadDevOptions reads the switch from the file, and ChannelStatus.
// Anyone may read it.
func (u *UI) loadDevOptions() {
	on := loadDeveloperOptions()
	u.mu.Lock()
	u.devopts.on = on
	u.mu.Unlock()
	u.loadChannel()
}

// loadChannel reads ChannelStatus.
func (u *UI) loadChannel() {
	d := u.hooks.Daemon
	if d == nil {
		return
	}
	u.mu.Lock()
	u.devopts.chSeq++
	seq := u.devopts.chSeq
	u.mu.Unlock()
	u.async(func() {
		info, err := d.ChannelStatus()
		u.mu.Lock()
		defer u.mu.Unlock()
		if seq != u.devopts.chSeq {
			return
		}
		u.devopts.ch.Loaded = true
		u.devopts.ch.Err = ""
		if err != nil {
			u.devopts.ch.Err = Describe(err)
			return
		}
		u.devopts.ch.Info = info
	})
}
