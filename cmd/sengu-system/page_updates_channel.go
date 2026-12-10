package main

import (
	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/kairos-io/sengu/pkg/guikit"
	"github.com/kairos-io/sengu/pkg/i18n"
	"github.com/kairos-io/sengu/pkg/isorelease"
)

// The CHANNEL section of the Updates page: Releases, or Main (development
// builds), the daemon's ChannelStatus and SetChannel (polkit's settings
// action). It shows with Developer options on (devopts.go) and always on
// Main; never where Main cannot be chosen (Trusted Boot).

// The question before Main, and the line when no release can be installed.
var (
	mainQuestion = i18n.Mark("Development builds come from every change to Sengu's main branch. They are not tested like releases and may break. You can return to releases at any time.")
	noRelease    = i18n.Mark("No release is available to install right now.")
)

// channelShown says whether the section shows now.
func (p *updatesPage) channelShown() bool {
	u := p.u
	st, _, _ := u.status()
	u.mu.Lock()
	defer u.mu.Unlock()
	return channelRowShown(u.devopts.on, u.devopts.ch, st)
}

// channelNow is the channel and whether the picker may change it.
func (p *updatesPage) channelNow() (string, bool) {
	u := p.u
	st, ok, _ := u.status()
	u.mu.Lock()
	defer u.mu.Unlock()
	return channelOf(st, u.devopts.ch), ok && u.sys.Admin && p.chanWorking == "" && !st.Busy() && u.inst.preparing == "" && !u.inst.active
}

// updateChannelClicks handles the two choices.
func (p *updatesPage) updateChannelClicks(gtx layout.Context) {
	main, rel := p.chanMain.Clicked(gtx), p.chanReleases.Clicked(gtx)
	if !main && !rel || !p.channelShown() {
		return
	}
	ch, enabled := p.channelNow()
	switch {
	case !enabled:
	case main && ch != channelMain:
		p.askMain()
	case rel && ch == channelMain:
		p.askReleases()
	}
}

// askMain confirms Main; the daemon asks for the password (polkit).
func (p *updatesPage) askMain() {
	p.u.mu.Lock()
	p.chanNote = ""
	p.u.mu.Unlock()
	p.u.ask(i18n.T("Use development builds?"), i18n.T(mainQuestion),
		choice{Label: i18n.T("Cancel"), Kind: guikit.ButtonSecondary},
		choice{Label: i18n.T("Use development builds"), Kind: guikit.ButtonPrimary, Do: func() { p.setChannel(channelMain, nil) }})
}

// askReleases goes back to Releases. A main build installed is asked
// whether to install the newest release now; with none known, the channel
// changes and the page says so.
func (p *updatesPage) askReleases() {
	u := p.u
	st, _, _ := u.status()
	u.mu.Lock()
	p.chanNote = ""
	installedMain := u.devopts.ch.Info.InstalledMain || isorelease.IsMainBuild(st.Installed)
	tag := st.ReturnTo
	if tag == "" {
		tag = newestTag(p.tags)
	}
	u.mu.Unlock()
	switch {
	case !installedMain:
		p.setChannel(channelReleases, nil)
	case tag == "":
		p.setChannel(channelReleases, func(st Status) {
			if st.ReturnTo == "" {
				u.mu.Lock()
				p.chanNote = i18n.T(noRelease)
				u.mu.Unlock()
			}
		})
	default:
		u.ask(i18n.T("Return to releases?"),
			i18n.Tf("This installs Sengu %s, which is older than the development build you run now. Your files and settings stay.", tag),
			choice{Label: i18n.T("Stay on development builds"), Kind: guikit.ButtonSecondary},
			choice{Label: i18n.Tf("Install %s", tag), Kind: guikit.ButtonPrimary, Do: func() {
				// Apply installs only a reviewed digest: the release goes
				// through the page's install path (Inspect, then Apply),
				// and only once the channel is Releases.
				p.setChannel(channelReleases, func(st Status) {
					t := st.ReturnTo
					if t == "" {
						t = tag
					}
					p.installTagConfirmed(t)
				})
			}})
	}
}

// setChannel sets the channel and, when it is set, reads the status and the
// channel again and runs then. A refusal is told as the other settings
// rows tell theirs.
func (p *updatesPage) setChannel(ch string, then func(Status)) {
	u, d := p.u, p.u.hooks.Daemon
	if d == nil || !u.sys.Admin {
		return
	}
	u.mu.Lock()
	p.chanWorking = i18n.T("Changing the update channel…")
	u.mu.Unlock()
	u.async(func() {
		err := d.SetChannel(ch)
		var st Status
		if err == nil {
			var serr error
			if st, serr = d.Status(); serr == nil {
				u.setStatus(st)
			}
		}
		u.mu.Lock()
		p.chanWorking = ""
		u.mu.Unlock()
		u.loadChannel()
		if err != nil {
			u.tell(i18n.T("Update channel"), Describe(err))
			return
		}
		p.refresh(false)
		if then != nil {
			then(st)
		}
	})
}

// notes are the page's lines about the channel, under the headline:
// channelNotes, and what the last channel change has to say. They show
// whether the Channel section does or not: after a return to Releases
// with Developer options off the section is gone, and the note must stay.
//
// The "no release" note holds only while its cause does: Releases, a main
// build installed, no ReturnTo and no release tag known. A refresh that
// changes any of them (a release found, the channel or the build changed)
// clears it for good.
func (p *updatesPage) notes(st Status) []string {
	out := channelNotes(st)
	p.u.mu.Lock()
	defer p.u.mu.Unlock()
	if p.chanNote == "" {
		return out
	}
	if st.Channel != channelReleases || !isorelease.IsMainBuild(st.Installed) || st.ReturnTo != "" || newestTag(p.tags) != "" {
		p.chanNote = ""
		return out
	}
	return append(out, p.chanNote)
}

// installTagConfirmed installs a release the user already confirmed.
func (p *updatesPage) installTagConfirmed(tag string) {
	ref, err := releaseRef(p.u.sys.Release, p.u.sys.Release.Flavor, p.u.sys.Release.Line(), tag)
	if err != nil {
		p.u.tell(i18n.Tf("Cannot install %s", tag), err.Error())
		return
	}
	p.u.startConfirmedInstall("Sengu "+tag, ref)
}

// installedLine is the line under the headline: the installed version and
// its image line.
func (p *updatesPage) installedLine(st Status) string {
	line := lineLabel(p.u.sys.Release.Image())
	if isorelease.IsMainBuild(st.Installed) {
		return i18n.Tf("Installed: Sengu %[1]s · development build · %[2]s", st.Installed, line)
	}
	return i18n.Tf("Installed: Sengu %[1]s · %[2]s", orUnknown(st.Installed), line)
}

// channelSection is the CHANNEL heading and its two choices, or nil.
func (p *updatesPage) channelSection() layout.Widget {
	if !p.channelShown() {
		return nil
	}
	u := p.u
	ch, enabled := p.channelNow()
	u.mu.Lock()
	working := p.chanWorking
	u.mu.Unlock()
	choices := []struct {
		id         string
		title, sub string
		click      *widget.Clickable
	}{
		{channelReleases, i18n.T("Releases"), i18n.T("Tested versions of Sengu. Recommended."), &p.chanReleases},
		{channelMain, i18n.T("Main (development builds)"), i18n.T("Every change to the main branch. May break."), &p.chanMain},
	}
	return func(gtx layout.Context) layout.Dimensions {
		var c col
		c.add(u.caps(i18n.T("Channel")))
		c.gap(10)
		c.add(func(gtx layout.Context) layout.Dimensions {
			var kids []layout.FlexChild
			for i, k := range choices {
				if i > 0 {
					kids = append(kids, layout.Rigid(layout.Spacer{Width: 10}.Layout))
				}
				kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if !enabled {
						gtx = gtx.Disabled()
					}
					return u.ChoiceCard(gtx, k.click, ch == k.id, k.title, k.sub)
				}))
			}
			return layout.Flex{}.Layout(gtx, kids...)
		})
		if working != "" {
			c.gap(10)
			c.add(u.spinnerLine(working))
		}
		if !u.sys.Admin {
			c.gap(8)
			c.add(u.dim(i18n.T("Only an administrator can change the update channel.")))
		}
		return c.layout(gtx)
	}
}
