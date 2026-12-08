package main

import (
	"fmt"
	"os"
	"sync"

	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/kairos-io/sengu/pkg/guikit"
	"github.com/kairos-io/sengu/pkg/i18n"
)

func init() {
	pageMakers[PAppearance] = func(u *UI) page { return &appearancePage{basePage: basePage{u}, dark: true} }
}

// lightNoteTiling is the light card's line where only the apps follow the
// choice: the bar, terminal, notifications and menus stay dark.
var lightNoteTiling = i18n.Mark("Apps use a light theme; the bar and menus stay dark")

// lightNoteCosmic is its line on COSMIC, where the whole desktop turns light.
var lightNoteCosmic = i18n.Mark("Light windows and panels")

// appearancePage is dark or light. Picking one applies it at once, as a
// preview: Continue keeps it, and leaving the page any other way puts back
// what was set before. Reading and writing run in the background (gsettings
// can take a moment), so the frame never waits.
type appearancePage struct {
	basePage
	list widget.List

	started      bool
	darkC, light widget.Clickable

	mu      sync.Mutex
	wg      sync.WaitGroup
	dark    bool
	picked  bool   // the user chose before the read came back
	busy    bool   // Continue is writing
	applied bool   // the write worked; Update goes on
	err     string // the write failed

	// tail is closed when the last background job has ended; the jobs run
	// one at a time, in the order they were asked for. Only the UI's
	// goroutine touches it.
	tail chan struct{}
	// saved is what was set before the preview, nil with no preview. Only
	// the jobs touch it.
	saved *Saved
}

// queue runs job after the ones queued before it.
func (p *appearancePage) queue(job func()) {
	before, done := p.tail, make(chan struct{})
	p.tail = done
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer close(done)
		if before != nil {
			<-before
		}
		job()
		p.invalidate()
	}()
}

// start reads what is set now, once, in the background.
func (p *appearancePage) start() {
	if p.started {
		return
	}
	p.started = true
	h := p.u.hooks
	p.queue(func() {
		dark := ReadColorScheme(h.Runner, h.Home, p.u.desktop)
		p.mu.Lock()
		if !p.picked {
			p.dark = dark
		}
		p.mu.Unlock()
	})
}

func (p *appearancePage) wait() { p.wg.Wait() }

func (p *appearancePage) invalidate() {
	if p.u.hooks.Invalidate != nil {
		p.u.hooks.Invalidate()
	}
}

// choose picks dark or light and shows it.
func (p *appearancePage) choose(dark bool) {
	h := p.u.hooks
	p.mu.Lock()
	if p.busy {
		p.mu.Unlock()
		return
	}
	p.dark, p.picked, p.err = dark, true, ""
	p.mu.Unlock()
	if h.Runner == nil {
		return
	}
	p.queue(func() {
		if p.saved == nil {
			s := SaveColorScheme(h.Runner, h.Home, p.u.desktop)
			p.saved = &s
		}
		if err := SetColorScheme(h.Runner, h.Home, p.u.desktop, dark); err != nil {
			p.mu.Lock()
			p.err = i18n.Tf("Could not change the appearance: %v", err)
			p.mu.Unlock()
		}
	})
}

// revert drops a preview that Continue did not keep.
func (p *appearancePage) revert() {
	h := p.u.hooks
	if h.Runner == nil {
		return
	}
	p.queue(func() {
		if p.saved == nil {
			return
		}
		if err := p.saved.Restore(h.Runner, h.Home, p.u.desktop); err != nil {
			fmt.Fprintf(os.Stderr, "sengu-welcome: restoring the appearance: %v\n", err)
		}
		p.mu.Lock()
		p.dark, p.picked, p.err = p.saved.Dark, false, ""
		p.mu.Unlock()
		p.saved = nil
	})
}

// holding keeps Skip and Go back while Continue writes the choice.
func (p *appearancePage) holding() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.busy || p.applied
}

func (p *appearancePage) Update(gtx layout.Context) {
	p.start()
	if p.darkC.Clicked(gtx) {
		p.choose(true)
	}
	if p.light.Clicked(gtx) {
		p.choose(false)
	}
	p.mu.Lock()
	done := p.applied
	p.applied = false
	p.mu.Unlock()
	if done {
		p.u.flow.Apply()
		p.u.flow.Next()
	}
}

// Continue writes the choice in the background and goes on when it worked. A
// failure is shown on the page and the flow stays, so the user can try again
// or skip.
func (p *appearancePage) Continue() {
	h := p.u.hooks
	if h.Runner == nil {
		p.u.flow.Next()
		return
	}
	p.mu.Lock()
	if p.busy {
		p.mu.Unlock()
		return
	}
	p.busy, p.err = true, ""
	dark := p.dark
	p.mu.Unlock()
	p.queue(func() {
		err := SetColorScheme(h.Runner, h.Home, p.u.desktop, dark)
		if err == nil {
			p.saved = nil
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.busy = false
		if err != nil {
			p.err = i18n.Tf("Could not change the appearance: %v", err)
		} else {
			p.applied = true
		}
	})
}

func (p *appearancePage) Body(gtx layout.Context) layout.Dimensions {
	u := p.u
	lightNote := lightNoteTiling
	if u.desktop == Cosmic {
		lightNote = lightNoteCosmic
	}
	p.mu.Lock()
	dark, busy, errText := p.dark, p.busy, p.err
	p.mu.Unlock()
	return u.scrolled(gtx, &p.list, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, guikit.Dp(gtx, 620))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		kids := []layout.FlexChild{
			layout.Rigid(u.Heading(i18n.T("Appearance"), i18n.T("Dark is Sengu's look. You can change it later in the Sengu menu."))),
			guikit.VGap(22),
		}
		switch {
		case errText != "":
			kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.Warning(gtx, errText) }), guikit.VGap(14))
		case busy:
			kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return u.Label(gtx, guikit.StSmall, guikit.ColDim, i18n.T("Applying…"))
			}), guikit.VGap(14))
		}
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return u.ChoiceCard(gtx, &p.darkC, dark, i18n.T("Dark"), i18n.T("Easy on the eyes, the Sengu look"))
				}),
				layout.Rigid(layout.Spacer{Width: 14}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return u.ChoiceCard(gtx, &p.light, !dark, i18n.T("Light"), i18n.T(lightNote))
				}))
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}
