package launcher

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fakeEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func load(t *testing.T, desktop, lang string, dirs ...string) []Result {
	t.Helper()
	got, err := loadApps(dirs, desktop, fakeEnv(map[string]string{"LANG": lang}), lookTryExec)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func byID(rs []Result) map[string]Result {
	m := map[string]Result{}
	for _, r := range rs {
		m[r.ID] = r
	}
	return m
}

func TestLoadAppsFilters(t *testing.T) {
	t.Parallel()
	got := load(t, "sway", "", "testdata/user", "testdata/apps")
	ids := map[string]Result{}
	for _, r := range got {
		ids[r.ID] = r
	}
	want := []string{"app:plain.desktop", "app:shadowed.desktop",
		"app:italian.desktop", "app:firefox.desktop", "app:sub-nested.desktop"}
	if len(ids) != len(want) {
		t.Fatalf("got %d results %v, want %v", len(ids), keys(ids), want)
	}
	for _, id := range want {
		if _, ok := ids[id]; !ok {
			t.Errorf("missing %s (have %v)", id, keys(ids))
		}
	}
	if ids["app:shadowed.desktop"].Title != "User Version" {
		t.Errorf("user file should win, got %q", ids["app:shadowed.desktop"].Title)
	}
	for i := 1; i < len(got); i++ {
		if strings.ToLower(got[i-1].Title) > strings.ToLower(got[i].Title) {
			t.Errorf("not sorted: %q before %q", got[i-1].Title, got[i].Title)
		}
	}
	p := ids["app:plain.desktop"]
	if !reflect.DeepEqual(p.Run.Argv, []string{"plain"}) || p.Detail != "A plain app" ||
		!reflect.DeepEqual(p.Keywords, []string{"web", "browser", "Thing"}) {
		t.Errorf("plain entry wrong: %+v", p)
	}
	// With GNOME the OnlyShowIn entry appears and NotShowIn=sway stays.
	if _, ok := byID(load(t, "GNOME", "", "testdata/apps"))["app:gnomeonly.desktop"]; !ok {
		t.Error("GnomeOnly should show under GNOME")
	}
}

func keys(m map[string]Result) []string {
	var k []string
	for id := range m {
		k = append(k, id)
	}
	return k
}

func TestLoadAppsLocale(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"it_IT.UTF-8": "Calcolatrice-IT",
		"it_CH.UTF-8": "Calcolatrice",
		"fr_FR.UTF-8": "Calculator",
		"":            "Calculator",
	}
	for lang, want := range cases {
		got := byID(load(t, "sway", lang, "testdata/apps"))["app:italian.desktop"].Title
		if got != want {
			t.Errorf("LANG=%q: title %q, want %q", lang, got, want)
		}
	}
}

func TestExecFieldCodes(t *testing.T) {
	t.Parallel()
	ok := []struct {
		in   string
		want []string
	}{
		{`firefox %u`, []string{"firefox"}},
		{`"/opt/My App/app" --x %F`, []string{"/opt/My App/app", "--x"}},
		{`env FOO=1 app %f`, []string{"env", "FOO=1", "app"}},
		{`app 100%%`, []string{"app", "100%"}},
		{`app --file=%f --icon %i`, []string{"app", "--file=", "--icon"}},
		{`sh -c "echo \"hi\" \$HOME \\ x"`, []string{"sh", "-c", `echo "hi" $HOME \ x`}},
		{`app "" x`, []string{"app", "", "x"}},
	}
	for _, c := range ok {
		got, err := ExecArgv(c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ExecArgv(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{`app "unterminated`, ``, `   `, `app %z`, `app %`} {
		if got, err := ExecArgv(bad); err == nil {
			t.Errorf("ExecArgv(%q) = %q, want error", bad, got)
		}
	}
}

func TestDesktopActions(t *testing.T) {
	t.Parallel()
	ff := byID(load(t, "sway", "", "testdata/apps"))["app:firefox.desktop"]
	if len(ff.Secondary) != 2 {
		t.Fatalf("want 2 secondary, got %+v", ff.Secondary)
	}
	p := ff.Secondary[1]
	if p.ID != "app:firefox.desktop#new-private-window" || p.Title != "New Private Window" ||
		p.Kind != KindAction || p.Icon != "firefox" ||
		!reflect.DeepEqual(p.Run.Argv, []string{"firefox", "--private-window"}) {
		t.Errorf("private window action wrong: %+v", p)
	}
}

func TestAppDirs(t *testing.T) {
	t.Parallel()
	got := AppDirs(fakeEnv(map[string]string{"HOME": "/h", "XDG_DATA_DIRS": "/a:/b"}))
	want := []string{"/h/.local/share/applications", "/h/.local/share/flatpak/exports/share/applications",
		"/a/applications", "/b/applications", "/var/lib/flatpak/exports/share/applications"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func writeDesktop(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[Desktop Entry]\nType=Application\n"+body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExecValueEscapes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeDesktop(t, filepath.Join(dir, "wine.desktop"),
		"Name=Wine\nExec=wine C:\\\\\\\\windows\\\\\\\\start.exe\nActions=a;\n\n[Desktop Action a]\nName=A\nExec=run\\sme \"two\\\\\\\\ words\"\n")
	r := byID(load(t, "sway", "", dir))["app:wine.desktop"]
	if want := []string{"wine", `C:\\windows\\start.exe`}; !reflect.DeepEqual(r.Run.Argv, want) {
		t.Errorf("argv %q, want %q", r.Run.Argv, want)
	}
	if len(r.Secondary) != 1 {
		t.Fatalf("secondary: %+v", r.Secondary)
	}
	// \s in the value is a space, so it splits the argument.
	if want := []string{"run", "me", `two\ words`}; !reflect.DeepEqual(r.Secondary[0].Run.Argv, want) {
		t.Errorf("action argv %q, want %q", r.Secondary[0].Run.Argv, want)
	}
}

func TestLoadAppsSymlinkedDir(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeDesktop(t, filepath.Join(root, "real", "sub", "x.desktop"), "Name=X\nExec=x\n")
	link := filepath.Join(root, "applications")
	if err := os.Symlink(filepath.Join(root, "real"), link); err != nil {
		t.Fatal(err)
	}
	got := byID(load(t, "sway", "", link))
	if _, ok := got["app:sub-x.desktop"]; !ok {
		t.Errorf("symlinked dir yielded %v", got)
	}
}

func TestExecArgvKeepsInvalidUTF8(t *testing.T) {
	t.Parallel()
	got, err := ExecArgv("/opt/caf\xe9/app %u")
	if err != nil || !reflect.DeepEqual(got, []string{"/opt/caf\xe9/app"}) {
		t.Errorf("got %q, %v", got, err)
	}
}

// Terminal=true marks the command, so the launcher runs it in a terminal.
func TestTerminalEntryIsMarked(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("htop.desktop", "[Desktop Entry]\nType=Application\nName=htop\nExec=htop\nTerminal=true\n")
	write("gui.desktop", "[Desktop Entry]\nType=Application\nName=Gui\nExec=gui\n")
	m := byID(load(t, "sway", "", dir))
	if !m["app:htop.desktop"].Run.Terminal || m["app:gui.desktop"].Run.Terminal {
		t.Fatalf("terminal flags: htop %v, gui %v", m["app:htop.desktop"].Run.Terminal, m["app:gui.desktop"].Run.Terminal)
	}
}

// MatchApp finds the desktop entry of a window's app ID: the entry's own
// ID, its StartupWMClass, or the last part of a reverse-DNS ID.
func TestMatchApp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("[Desktop Entry]\nType=Application\nExec=x\n"+body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("org.mozilla.firefox.desktop", "Name=Firefox\nIcon=firefox\n")
	write("code.desktop", "Name=Code\nIcon=vscode\nStartupWMClass=Code-OSS\n")
	write("foot.desktop", "Name=Foot\nIcon=foot\n")
	// i3's st: its WM_CLASS class is its termname, not its command.
	write("st.desktop", "Name=Terminal\nIcon=utilities-terminal\nStartupWMClass=xterm-256color\n")
	write("org.gnome.Nautilus.desktop", "Name=Files\nIcon=org.gnome.Nautilus\n")
	apps := load(t, "sway", "", dir)
	for _, c := range []struct{ id, want string }{
		{"org.mozilla.firefox", "Firefox"},
		{"firefox", "Firefox"},
		{"code-oss", "Code"},
		{"foot", "Foot"},
		{"xterm-256color", "Terminal"},
		{"org.gnome.Nautilus", "Files"},
		{"Nautilus", "Files"},
		{"nothing", ""},
	} {
		r, ok := MatchApp(apps, c.id)
		if r.Title != c.want || ok != (c.want != "") {
			t.Errorf("MatchApp(%q) = %q %v, want %q", c.id, r.Title, ok, c.want)
		}
	}
	if r, _ := MatchApp(apps, "code-oss"); r.WMClass != "Code-OSS" {
		t.Errorf("WMClass %q", r.WMClass)
	}
}
