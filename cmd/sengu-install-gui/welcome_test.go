package main

import (
	"image"
	"os"
	"strings"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/kairos-io/sengu/pkg/i18n"
)

// The first page speaks to a person who only wants a computer that works:
// it says what Sengu does, never the names of the mechanism. This holds the
// installer's and Sengu System's messages to that.
func TestMessagesDoNotNameTheMechanism(t *testing.T) {
	for _, pot := range []string{
		"../../pkg/i18n/po/sengu-installer/sengu-installer.pot",
		"../../pkg/i18n/po/sengu-system/sengu-system.pot",
	} {
		b, err := os.ReadFile(pot)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if !strings.HasPrefix(line, "msgid ") {
				continue
			}
			if strings.Contains(strings.ToLower(line), "immutable") {
				t.Errorf("%s: %s", pot, line)
			}
			switch line {
			case `msgid "ACTIVE"`, `msgid "PASSIVE"`:
				t.Errorf("%s: %s", pot, line)
			}
		}
	}
}

// The first page must hold all of its text at 1024x768, the smallest
// screen, in every language and with the software rendering line: a
// paragraph that does not fit is not drawn at all, so the person would
// never read why the screen is slow.
func TestWelcomeFitsTheSmallestScreen(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage() })
	for _, lang := range []string{"", "it", "es"} {
		if lang == "" {
			i18n.SetLanguage()
		} else if i18n.SetLanguage(lang) != lang {
			t.Fatalf("no %s catalog", lang)
		}
		for _, c := range []struct {
			name         string
			software, vm bool
			gpuClass     string
		}{
			{"hardware", false, false, ""},
			{"software", true, false, ""},
			{"software-vm-image", true, true, ""},
			{"software-firmware", true, false, "firmware"},
		} {
			u := fixture(t, false)
			u.software, u.vmImage, u.gpuClass = c.software, c.vm, c.gpuClass
			var ops op.Ops
			gtx := layout.Context{
				Ops:         &ops,
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
				Constraints: layout.Exact(image.Pt(1024, 768)),
				Now:         u.now(),
			}
			var room image.Point
			u.win.Layout(gtx, nil, func(gtx layout.Context) layout.Dimensions {
				return u.Frame(gtx, u.steps(), func(gtx layout.Context) layout.Dimensions {
					room = gtx.Constraints.Max
					return layout.Dimensions{Size: room}
				}, u.footer)
			})
			if room.Y == 0 {
				t.Fatal("the frame gave the page no room")
			}
			gtx.Constraints = layout.Constraints{Max: image.Pt(room.X, 1<<20)}
			if got := u.welcome(gtx).Size.Y; got > room.Y {
				t.Errorf("%q %s: the page needs %d px, the screen has %d", lang, c.name, got, room.Y)
			}
		}
	}
}
