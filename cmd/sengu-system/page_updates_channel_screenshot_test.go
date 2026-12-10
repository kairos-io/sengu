package main

import (
	"image"
	"testing"
	"time"
)

// The update channel's goldens: the Updates page on Main with a newer
// development build, the return-to-releases question, and the About page
// with Developer options. The harness is page_updates_screenshot_test.go's;
// `go test -tags nox11,novulkan -run TestChannelScreenshots
// ./cmd/sengu-system/ -update` rewrites them.
func TestChannelScreenshots(t *testing.T) {
	needGPU(t)
	size := image.Pt(1100, 720)
	settle := func(u *UI) {
		u.pageAt = time.Time{}
	}

	t.Run("updates-channel-main", func(t *testing.T) {
		u, d := channelUI(t, Status{State: StateUpdateAvailable, Installed: testOldStamp, Latest: testStamp, Channel: "main"},
			ChannelInfo{Channel: "main", Available: true, InstalledMain: true})
		u.now = func() time.Time { return updatesAutoClock }
		d.mu.Lock()
		d.auto = AutoStatus{Enabled: true}
		d.mu.Unlock()
		p := openUpdates(t, u)
		eventually(t, "the page's reads", func() bool {
			u.mu.Lock()
			defer u.mu.Unlock()
			return p.auto.Loaded && p.boot.Loaded && len(p.tags) > 0
		})
		eventually(t, "the history read", func() bool { return contains(d.called(), "UpdateHistory") })
		settle(u)
		updatesAutoCompare(t, "updates-channel-main", updatesAutoRender(t, u, size))
	})

	t.Run("updates-channel-return-dialog", func(t *testing.T) {
		u, d := channelUI(t, Status{State: StateUpToDate, Installed: testStamp, Latest: testStamp, Channel: "main", ReturnTo: "v0.4.0"},
			ChannelInfo{Channel: "main", Available: true, InstalledMain: true})
		u.now = func() time.Time { return updatesAutoClock }
		p := openUpdates(t, u)
		eventually(t, "the page's reads", func() bool {
			u.mu.Lock()
			defer u.mu.Unlock()
			return p.auto.Loaded && p.boot.Loaded && len(p.tags) > 0
		})
		eventually(t, "the history read", func() bool { return contains(d.called(), "UpdateHistory") })
		p.chanReleases.Click()
		p.Update(gtxOf(1100, 720))
		waitQuestion(t, u, "Return to releases?")
		settle(u)
		updatesAutoCompare(t, "updates-channel-return-dialog", updatesAutoRender(t, u, size))
	})

	t.Run("about-developer-options", func(t *testing.T) {
		u, _ := channelUI(t, Status{State: StateUpToDate, Installed: "v1.0.0", Latest: "v1.0.0", Channel: "releases"},
			ChannelInfo{Channel: "releases", Available: true})
		u.now = func() time.Time { return updatesAutoClock }
		if err := saveDeveloperOptions(true); err != nil {
			t.Fatal(err)
		}
		openAbout(t, u)
		settle(u)
		// Taller, so the row at the bottom is not under the footer.
		updatesAutoCompare(t, "about-developer-options", updatesAutoRender(t, u, image.Pt(1100, 800)))
	})
}
