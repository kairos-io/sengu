package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func appearanceUI(t *testing.T, d Desktop, r *fakeRunner) (*UI, *recorder, *appearancePage) {
	t.Helper()
	u, rec := newRecorded(NewFlow(d), d)
	u.hooks.Runner, u.hooks.Home = r, t.TempDir()
	to(u, PAppearance)
	p := u.page().(*appearancePage)
	p.start()
	p.wait()
	return u, rec, p
}

func TestAppearanceShowsWhatIsSet(t *testing.T) {
	get := "gsettings get org.gnome.desktop.interface color-scheme"
	_, _, p := appearanceUI(t, Sway, &fakeRunner{out: map[string]string{get: "'prefer-light'\n"}})
	if p.dark {
		t.Fatal("the page must show the light scheme that is set")
	}
	_, _, p = appearanceUI(t, Sway, &fakeRunner{fail: []string{"gsettings"}})
	if !p.dark {
		t.Fatal("unknown means dark")
	}
}

func TestAppearanceContinueApplies(t *testing.T) {
	u, _, p := appearanceUI(t, Cosmic, &fakeRunner{})
	p.choose(false)
	p.Continue()
	p.wait()
	p.mu.Lock()
	done := p.applied
	p.mu.Unlock()
	if !done {
		t.Fatalf("not applied: %q", p.err)
	}
	if got := readFile(t, filepath.Join(u.hooks.Home, ".config/cosmic/com.system76.CosmicTheme.Mode/v1/is_dark")); got != "false" {
		t.Errorf("is_dark = %q", got)
	}
}

func TestAppearanceFailureStaysWithAnError(t *testing.T) {
	u, _, p := appearanceUI(t, Sway, &fakeRunner{fail: []string{"gsettings set"}})
	p.Continue()
	p.wait()
	if u.flow.Current() != PAppearance || !strings.Contains(p.err, "Could not change the appearance") || p.applied {
		t.Fatalf("page %s, err %q, applied %v", u.flow.Current(), p.err, p.applied)
	}
}

func TestAppearanceSwayLeavesCosmicAlone(t *testing.T) {
	u, _, p := appearanceUI(t, Sway, &fakeRunner{})
	p.Continue()
	p.wait()
	if _, err := os.Stat(filepath.Join(u.hooks.Home, ".config", "cosmic")); err == nil {
		t.Fatal("sway wrote COSMIC files")
	}
}

func TestAppearancePicksArePreviewedAtOnce(t *testing.T) {
	u, _, p := appearanceUI(t, Cosmic, &fakeRunner{})
	isDark := filepath.Join(u.hooks.Home, ".config/cosmic/com.system76.CosmicTheme.Mode/v1/is_dark")
	for _, dark := range []bool{false, true, false} {
		p.choose(dark)
		p.wait()
		if got := readFile(t, isDark); got != fmt.Sprint(dark) {
			t.Fatalf("is_dark = %q after picking dark=%v", got, dark)
		}
	}
	if u.flow.Current() != PAppearance {
		t.Fatal("a preview must stay on the page")
	}
}

func TestAppearanceLeavingRestoresWhatWasSet(t *testing.T) {
	for name, leave := range map[string]func(u *UI){
		"skip":       (*UI).skipPage,
		"go back":    (*UI).prev,
		"skip setup": func(u *UI) { u.askSkip(); u.answerSkip(true) },
		"close":      func(u *UI) { u.Destroyed(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			get := "gsettings get org.gnome.desktop.interface "
			r := &fakeRunner{out: map[string]string{
				get + "color-scheme": "'default'\n",
				get + "gtk-theme":    "'Adwaita-dark'\n",
			}}
			u, _, p := appearanceUI(t, Sway, r)
			p.choose(false)
			p.choose(true)
			p.choose(false)
			leave(u)
			p.wait()
			calls := strings.Join(r.called(), "\n")
			want := "gsettings set org.gnome.desktop.interface color-scheme 'default'\n" +
				"gsettings set org.gnome.desktop.interface gtk-theme 'Adwaita-dark'"
			if !strings.HasSuffix(calls, want) {
				t.Fatalf("calls:\n%s", calls)
			}
			if _, err := os.Stat(filepath.Join(u.hooks.Home, ".config/gtk-3.0/settings.ini")); !os.IsNotExist(err) {
				t.Fatalf("settings.ini was not there before: %v", err)
			}
			if !p.dark {
				t.Fatal("the cards must show what is set again")
			}
		})
	}
}

func TestAppearanceContinueKeepsThePreview(t *testing.T) {
	u, _, p := appearanceUI(t, Cosmic, &fakeRunner{})
	isDark := filepath.Join(u.hooks.Home, ".config/cosmic/com.system76.CosmicTheme.Mode/v1/is_dark")
	p.choose(false)
	p.Continue()
	p.wait()
	u.Destroyed(nil)
	p.wait()
	if got := readFile(t, isDark); got != "false" {
		t.Fatalf("is_dark = %q, Continue must keep light", got)
	}
}

// slowRunner takes a moment over each write.
type slowRunner struct{ *fakeRunner }

func (r slowRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "set" {
		time.Sleep(20 * time.Millisecond)
	}
	return r.fakeRunner.Run(ctx, name, args...)
}

func TestAppearanceCloseWaitsForARestoreOfAPageLeft(t *testing.T) {
	r := &fakeRunner{out: map[string]string{"gsettings get org.gnome.desktop.interface color-scheme": "'prefer-dark'\n"}}
	u, _, p := appearanceUI(t, Sway, r)
	u.hooks.Runner = slowRunner{r}
	p.choose(false)
	u.skipPage()
	u.Destroyed(nil)
	calls := r.called()
	if got := calls[len(calls)-1]; got != "gsettings set org.gnome.desktop.interface color-scheme 'prefer-dark'" {
		t.Fatalf("last call when the window is gone = %q", got)
	}
}
