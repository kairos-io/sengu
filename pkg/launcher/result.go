// Package launcher holds the pure-Go model behind the Sengu launcher: the
// Result every provider fills, and the index of installed desktop entries.
// It must stay free of cgo and of any GUI import.
package launcher

// Kind says what a Result is, so the window can group and rank it.
type Kind int

const (
	KindApp Kind = iota
	KindAction
	KindSetting
	KindToggle
	KindFlathub
)

// Command is exec'd detached, never through a shell.
type Command struct {
	Argv []string
	Dir  string
	// Terminal is a desktop entry's Terminal=true: the window runs Argv
	// in the session's terminal.
	Terminal bool
}

// Result is one row in the launcher.
type Result struct {
	// ID is "app:firefox.desktop", "action:Power/restart", "setting:network",
	// "toggle:wifi" or "flathub:org.gimp.GIMP".
	ID     string
	Kind   Kind
	Title  string
	Detail string
	Icon   string // icon name or absolute path
	// WMClass is an app's StartupWMClass: the window class or app ID its
	// windows have when it is not the desktop entry's ID.
	WMClass  string
	Keywords []string
	Run      Command
	// Confirm, when set, is the "Press ↵ again to …" text.
	Confirm   string
	Secondary []Result
}
