package launcher

import "github.com/kairos-io/sengu/pkg/i18n"

type settingsPage struct {
	page, title string
	keywords    []string
	needsSystem bool // dropped on the live desktop
	cosmicOnly  bool
}

var settingsPages = []settingsPage{
	{"network", i18n.Mark("Network"), []string{"wifi", "wi-fi", "vpn", "firewall", "ethernet", "remote"}, false, false},
	{"bluetooth", i18n.Mark("Bluetooth"), []string{"headphones", "pair"}, false, false},
	{"printers", i18n.Mark("Printers"), []string{"printer", "print"}, false, false},
	{"users", i18n.Mark("Users"), []string{"user", "password", "account", "fingerprint"}, true, false},
	{"disks", i18n.Mark("Disks"), []string{"disk", "usb", "mount", "share"}, false, false},
	{"backup", i18n.Mark("Backup"), []string{"backup", "restore"}, true, false},
	{"updates", i18n.Mark("Updates"), []string{"update", "upgrade", "firmware", "rollback"}, true, false},
	{"look", i18n.Mark("Look & feel"), []string{"look", "theme", "dock", "effects", "dark"}, false, true},
	{"apps", i18n.Mark("Apps"), []string{"apps", "flathub", "install"}, true, false},
	{"security", i18n.Mark("Security"), []string{"encryption", "recovery key"}, true, false},
	{"shortcuts", i18n.Mark("Keyboard shortcuts"), []string{"keyboard", "shortcut", "keys", "hotkey", "bindings"}, false, false},
	{"extensions", i18n.Mark("Extensions"), []string{"extension", "sysext"}, true, false},
	{"compatibility", i18n.Mark("Compatibility"), []string{"glibc", "appimage"}, true, false},
	{"desktop", i18n.Mark("Desktop & image"), []string{"desktop", "image", "switch"}, true, false},
	{"about", i18n.Mark("About"), []string{"about", "version"}, false, false},
}

// Settings is the Sengu System pages, without Look & feel (COSMIC only).
// live drops the pages that need an installed system.
func Settings(live bool) []Result { return SettingsFor(live, false) }

// SettingsFor is Settings, with Look & feel when cosmic is true.
func SettingsFor(live, cosmic bool) []Result {
	var out []Result
	for _, p := range settingsPages {
		if (live && p.needsSystem) || (p.cosmicOnly && !cosmic) {
			continue
		}
		title := i18n.T(p.title)
		out = append(out, Result{
			ID: "setting:" + p.page, Kind: KindSetting, Title: title, Detail: "Sengu System",
			Keywords: withTitle(p.title, title, p.keywords), Run: Command{Argv: []string{"sengu", "system", p.page}},
		})
	}
	return out
}
