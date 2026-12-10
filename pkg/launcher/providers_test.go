package launcher

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/kairos-io/sengu/pkg/flatpak"
)

const swayList = "Apps\t󰀻\nInstall apps\t󰏗\nWi-Fi\t󰖩\nBluetooth\t󰂯\nAudio\t󰕾\nCapture\t󰄀\nEmoji\t󰞅\nNight light\t󰖔\nClipboard\t󰅍\nSystem\t󰒓\nUpdate\t󰚰\nExtensions\t󰏓\nBackup\t󰁯\nWelcome\t󰋜\nHelp\t󰌌\nPower\t󰐥\n"

func resByID(rs []Result) map[string]Result {
	m := map[string]Result{}
	for _, r := range rs {
		m[r.ID] = r
	}
	return m
}

func TestActionsFromList(t *testing.T) {
	rs := Actions([]byte(swayList), false)
	m := resByID(rs)
	for _, id := range []string{"action:Capture/whole", "action:Capture/area", "action:Update", "action:Emoji",
		"action:Clipboard", "action:Help", "action:Welcome", "action:Install apps", "action:Extensions", "action:Backup", "action:Night light"} {
		if _, ok := m[id]; !ok {
			t.Errorf("missing %s", id)
		}
	}
	for _, id := range []string{"action:Apps", "action:Wi-Fi", "action:Bluetooth", "action:Audio", "action:System"} {
		if _, ok := m[id]; ok {
			t.Errorf("%s must not be an action", id)
		}
	}
	power := 0
	for _, r := range rs {
		if strings.HasPrefix(r.ID, "action:Power/") {
			power++
		}
	}
	if power != 5 {
		t.Errorf("Power children = %d, want 5", power)
	}
	want := map[string]string{"Power/restart": "Press ↵ again to restart", "Power/poweroff": "Press ↵ again to power off",
		"Power/logout": "Press ↵ again to log out", "Power/lock": "", "Power/suspend": ""}
	for k, c := range want {
		if got := m["action:"+k].Confirm; got != c {
			t.Errorf("%s Confirm = %q, want %q", k, got, c)
		}
	}
	if got := m["action:Capture/area"].Run.Argv; strings.Join(got, "|") != "sengu-menu|Capture|area" {
		t.Errorf("argv %v", got)
	}
	if m["action:Capture/whole"].Title != "Take a screenshot" || m["action:Clipboard"].Title != "Clipboard history" {
		t.Error("titles")
	}
}

func TestActionsLive(t *testing.T) {
	rs := Actions([]byte("Install Sengu\t󰋊\nApps\t󰀻\nPower\t󰐥\n"), true)
	if len(rs) == 0 || rs[0].Title != "Install Sengu" {
		t.Fatalf("first = %+v", rs)
	}
	if got := rs[0].Run.Argv; len(got) != 2 || got[1] != "Install Sengu" {
		t.Errorf("argv %q", got)
	}
	power := 0
	for _, r := range rs {
		if r.Title == "Lock" {
			t.Error("Lock on live")
		}
		if strings.HasPrefix(r.ID, "action:Power/") {
			power++
		}
	}
	if power != 4 {
		t.Errorf("Power results on live = %d, want 4", power)
	}
}

func TestActionTitlesForEveryEntry(t *testing.T) {
	list := "Install Sengu\nInstall apps\nCapture\nEmoji\nNight light\nScreen reader\nClipboard\nUpdate\nExtensions\nBackup\nRecovery key\nWelcome\nHelp\nPower\n"
	want := map[string]string{
		"action:Install Sengu": "Install Sengu", "action:Install apps": "Install apps",
		"action:Capture/whole": "Take a screenshot", "action:Capture/area": "Screenshot of an area or window",
		"action:Emoji": "Emoji", "action:Night light": "Night light", "action:Screen reader": "Screen reader",
		"action:Clipboard": "Clipboard history", "action:Update": "Check for updates",
		"action:Extensions": "Extensions", "action:Backup": "Backup", "action:Recovery key": "Recovery key",
		"action:Welcome": "Welcome", "action:Help": "Keyboard shortcuts",
		"action:Power/lock": "Lock", "action:Power/logout": "Log out", "action:Power/suspend": "Suspend",
		"action:Power/restart": "Restart", "action:Power/poweroff": "Power off",
	}
	got := resByID(Actions([]byte(list), false))
	for id, title := range want {
		r, ok := got[id]
		if !ok || r.Title != title {
			t.Errorf("%s: %q (present %v), want %q", id, r.Title, ok, title)
		}
		if id == "action:Update" && strings.Join(r.Run.Argv, "|") != "sengu-menu|Update" {
			t.Errorf("update argv %v", r.Run.Argv)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d results, want %d", len(got), len(want))
	}
}

func TestSettingsLive(t *testing.T) {
	all := resByID(SettingsFor(false, true))
	live := resByID(Settings(true))
	for _, p := range []string{"apps", "updates", "desktop", "extensions", "backup", "security", "users", "compatibility"} {
		if _, ok := all["setting:"+p]; !ok {
			t.Errorf("full list lacks %s", p)
		}
		if _, ok := live["setting:"+p]; ok {
			t.Errorf("live keeps %s", p)
		}
	}
	for _, p := range []string{"network", "bluetooth", "printers", "disks", "shortcuts", "about"} {
		if _, ok := live["setting:"+p]; !ok {
			t.Errorf("live lacks %s", p)
		}
	}
	if _, ok := resByID(Settings(false))["setting:look"]; ok {
		t.Error("look without COSMIC")
	}
	if got := strings.Join(all["setting:network"].Run.Argv, " "); got != "sengu system network" {
		t.Errorf("run %q", got)
	}
}

func TestFlathubOnlyNotInstalled(t *testing.T) {
	cat, err := flatpak.LoadCatalog(filepath.Join("..", "flatpak", "testdata"))
	if err != nil {
		t.Fatal(err)
	}
	// "org" matches every app's ID, so there are more than three.
	if n := len(cat.Search("org")); n < 4 {
		t.Fatalf("fixture too small: %d", n)
	}
	rs := Flathub(cat, "org", nil)
	if len(rs) != 3 {
		t.Fatalf("got %d, want 3", len(rs))
	}
	skip := rs[0].ID[len("flathub:"):]
	rs2 := Flathub(cat, "org", map[string]bool{skip: true})
	for _, r := range rs2 {
		if r.ID == "flathub:"+skip {
			t.Error("installed app listed")
		}
	}
	gimp := Flathub(cat, "gimp", nil)
	if len(gimp) == 0 {
		t.Fatal("no gimp")
	}
	if got := strings.Join(gimp[0].Run.Argv, " "); got != "sengu system apps details "+gimp[0].ID[len("flathub:"):] {
		t.Errorf("run %q", got)
	}
	if gimp[0].Kind != KindFlathub {
		t.Error("kind")
	}
	if len(Flathub(cat, "", nil)) != 0 {
		t.Error("empty query")
	}
}

func TestUpdateItem(t *testing.T) {
	r, ok := UpdateItem(map[string]dbus.Variant{"staged": dbus.MakeVariant("v1.1")})
	if !ok || r.Title != "Sengu 1.1 is ready to install" {
		t.Errorf("%v %+v", ok, r)
	}
	if _, ok := UpdateItem(map[string]dbus.Variant{"staged": dbus.MakeVariant(""), "state": dbus.MakeVariant("idle")}); ok {
		t.Error("nothing staged")
	}
	if _, ok := UpdateItem(nil); ok {
		t.Error("nil")
	}
	r, ok = UpdateItem(map[string]dbus.Variant{"state": dbus.MakeVariant("update-available"), "latest": dbus.MakeVariant("v1.2")})
	if !ok || r.Title != "Sengu 1.2 is available" {
		t.Errorf("%v %+v", ok, r)
	}
}

func TestFlathubSkipsInvalidIDs(t *testing.T) {
	xml := `<components origin="flathub"><component type="desktop-application"><id>bad-id</id><name>Bad</name><summary>x</summary><bundle type="flatpak">app/bad-id/x86_64/stable</bundle></component>` +
		`<component type="desktop-application"><id>org.good.App</id><name>Bad Good</name><summary>x</summary><bundle type="flatpak">app/org.good.App/x86_64/stable</bundle></component></components>`
	cat, err := flatpak.ParseCatalog(strings.NewReader(xml), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Search("bad")) != 2 {
		t.Fatalf("fixture: %d apps", len(cat.Search("bad")))
	}
	rs := Flathub(cat, "bad", nil)
	if len(rs) != 1 || rs[0].ID != "flathub:org.good.App" {
		t.Errorf("got %+v", rs)
	}
}

// The Power pill fills the field with "power": every power action must
// answer it, not only "Power off".
func TestPowerQueryFindsEveryPowerAction(t *testing.T) {
	t.Parallel()
	all := Actions([]byte("Capture\nPower\n"), false)
	n := 0
	for _, s := range Search("power", all, nil) {
		for _, r := range s.Results {
			if strings.HasPrefix(r.ID, "action:Power/") {
				n++
			}
		}
	}
	if n != 5 {
		t.Fatalf("\"power\" finds %d power actions, want 5", n)
	}
}
