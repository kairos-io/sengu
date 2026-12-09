package launcher

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// AppDirs lists the applications directories to index, highest priority
// first: $XDG_DATA_HOME, its flatpak exports, each $XDG_DATA_DIRS entry, then
// the system flatpak exports.
func AppDirs(getenv func(string) string) []string {
	home := getenv("XDG_DATA_HOME")
	if home == "" {
		if h := getenv("HOME"); h != "" {
			home = filepath.Join(h, ".local", "share")
		}
	}
	dataDirs := getenv("XDG_DATA_DIRS")
	if dataDirs == "" {
		dataDirs = "/usr/local/share:/usr/share"
	}
	var bases []string
	if home != "" {
		bases = append(bases, home, filepath.Join(home, "flatpak", "exports", "share"))
	}
	bases = append(bases, strings.Split(dataDirs, ":")...)
	bases = append(bases, "/var/lib/flatpak/exports/share")

	seen := map[string]bool{}
	var out []string
	for _, b := range bases {
		if b == "" {
			continue
		}
		d := filepath.Join(b, "applications")
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

// LoadApps indexes the .desktop files under dirs, which are applications
// directories in priority order (see AppDirs): a file in an earlier dir
// shadows one with the same desktop-file ID in a later dir. desktop is the
// XDG_CURRENT_DESKTOP value. The Name locale comes from $LANG. Results are
// sorted by Title.
func LoadApps(dirs []string, desktop string) ([]Result, error) {
	return loadApps(dirs, desktop, os.Getenv, lookTryExec)
}

func loadApps(dirs []string, desktop string, getenv func(string) string, tryExec func(string) bool) ([]Result, error) {
	langs := localeKeys(getenv("LANG"))
	var desktops []string
	for _, d := range strings.Split(desktop, ":") {
		if d != "" {
			desktops = append(desktops, d)
		}
	}
	seen := map[string]bool{}
	var out []Result
	for _, dir := range dirs {
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue // a missing dir is normal
		}
		var files []string
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".desktop") {
				files = append(files, p)
			}
			return nil // unreadable entries are skipped
		})
		sort.Strings(files)
		for _, p := range files {
			rel, _ := filepath.Rel(root, p)
			id := strings.ReplaceAll(filepath.ToSlash(rel), "/", "-")
			if seen[id] {
				continue
			}
			// A hidden user entry still shadows the system one.
			seen[id] = true
			r, ok := entryResult(p, id, desktops, langs, tryExec)
			if ok {
				out = append(out, r)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Title), strings.ToLower(out[j].Title)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// localeKeys turns "it_IT.UTF-8@euro" into ["it_IT", "it"].
func localeKeys(lang string) []string {
	if i := strings.IndexAny(lang, ".@"); i >= 0 {
		lang = lang[:i]
	}
	if lang == "" || lang == "C" || lang == "POSIX" {
		return nil
	}
	keys := []string{lang}
	if i := strings.Index(lang, "_"); i > 0 {
		keys = append(keys, lang[:i])
	}
	return keys
}

func lookTryExec(name string) bool {
	if filepath.IsAbs(name) {
		st, err := os.Stat(name)
		return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
	}
	_, err := exec.LookPath(name)
	return err == nil
}

type group map[string]string

// parseDesktop returns the groups of a desktop file, keyed by header.
func parseDesktop(path string) (map[string]group, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	groups := map[string]group{}
	var cur group
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' && line[len(line)-1] == ']' {
			cur = group{}
			groups[line[1:len(line)-1]] = cur
			continue
		}
		if cur == nil {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if _, dup := cur[k]; !dup {
			cur[k] = strings.TrimSpace(v)
		}
	}
	return groups, sc.Err()
}

func (g group) localized(key string, langs []string) string {
	for _, l := range langs {
		if v := g[key+"["+l+"]"]; v != "" {
			return unescape(v)
		}
	}
	return unescape(g[key])
}

// unescape applies the Desktop Entry string escapes \s \n \t \r \\.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 's':
			b.WriteByte(' ')
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ";") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func anyIn(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

func entryResult(path, id string, desktops, langs []string, tryExec func(string) bool) (Result, bool) {
	groups, err := parseDesktop(path)
	if err != nil {
		return Result{}, false
	}
	e := groups["Desktop Entry"]
	if e == nil || e["Type"] != "Application" || e["NoDisplay"] == "true" || e["Hidden"] == "true" {
		return Result{}, false
	}
	if only := splitList(e["OnlyShowIn"]); len(only) > 0 && !anyIn(only, desktops) {
		return Result{}, false
	}
	if anyIn(splitList(e["NotShowIn"]), desktops) {
		return Result{}, false
	}
	if t := e["TryExec"]; t != "" && !tryExec(t) {
		return Result{}, false
	}
	title := e.localized("Name", langs)
	if title == "" {
		return Result{}, false
	}
	argv, err := ExecArgv(unescape(e["Exec"]))
	if err != nil {
		return Result{}, false
	}
	r := Result{
		ID:      "app:" + id,
		Kind:    KindApp,
		Title:   title,
		Detail:  e.localized("Comment", langs),
		Icon:    e["Icon"],
		WMClass: e["StartupWMClass"],
		Run:     Command{Argv: argv, Dir: e["Path"], Terminal: e["Terminal"] == "true"},
	}
	r.Keywords = append(r.Keywords, splitList(e.localized("Keywords", langs))...)
	if gn := e.localized("GenericName", langs); gn != "" {
		r.Keywords = append(r.Keywords, gn)
	}
	for _, name := range splitList(e["Actions"]) {
		a := groups["Desktop Action "+name]
		if a == nil {
			continue
		}
		at := a.localized("Name", langs)
		aargv, err := ExecArgv(unescape(a["Exec"]))
		if at == "" || err != nil {
			continue
		}
		icon := a["Icon"]
		if icon == "" {
			icon = r.Icon
		}
		r.Secondary = append(r.Secondary, Result{
			ID:    r.ID + "#" + name,
			Kind:  KindAction,
			Title: at,
			Icon:  icon,
			Run:   Command{Argv: aargv, Dir: r.Run.Dir, Terminal: r.Run.Terminal},
		})
	}
	return r, true
}

// ExecArgv splits a desktop-entry Exec value into an argv. It follows the
// Desktop Entry spec: arguments are separated by unquoted whitespace, double
// quotes group and allow \" \` \$ \\ escapes, field codes are dropped and %%
// becomes %. An unterminated quote is an error.
func ExecArgv(execLine string) ([]string, error) {
	var argv []string
	var cur strings.Builder
	has := false // the current arg exists even if empty (quoted) or holds text
	inQuote := false
	flush := func() {
		if has {
			argv = append(argv, cur.String())
		}
		cur.Reset()
		has = false
	}
	// Every syntax character is ASCII, so walk bytes and keep invalid UTF-8.
	rs := []byte(execLine)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case inQuote && c == '"':
			inQuote = false
		case inQuote && c == '\\' && i+1 < len(rs) && strings.IndexByte("\"`$\\", rs[i+1]) >= 0:
			i++
			cur.WriteByte(rs[i])
		case !inQuote && c == '"':
			inQuote = true
			has = true
		case !inQuote && (c == ' ' || c == '\t'):
			flush()
		case c == '%':
			if i+1 >= len(rs) {
				return nil, errors.New("exec: trailing %")
			}
			i++
			switch rs[i] {
			case '%':
				cur.WriteByte('%')
				has = true
			case 'f', 'F', 'u', 'U', 'i', 'c', 'k', 'd', 'D', 'n', 'N', 'v', 'm':
				// field code: dropped
			default:
				return nil, fmt.Errorf("exec: invalid field code %%%c", rs[i])
			}
		default:
			cur.WriteByte(c)
			has = true
		}
	}
	if inQuote {
		return nil, errors.New("exec: unterminated quote")
	}
	flush()
	if len(argv) == 0 {
		return nil, errors.New("exec: empty command")
	}
	return argv, nil
}

// MatchApp finds the app (from LoadApps) whose windows have the Wayland
// app ID or X11 class appID, as the window switcher shows them. In order:
// the desktop entry's ID is appID, its StartupWMClass is appID (any case),
// the ID is appID in another case, the last part of a reverse-DNS ID is
// appID ("org.mozilla.firefox" for "firefox", "org.gnome.Nautilus" for
// "nautilus"), or the command's name is appID.
func MatchApp(apps []Result, appID string) (Result, bool) {
	if appID == "" {
		return Result{}, false
	}
	stem := func(r Result) string {
		return strings.TrimSuffix(strings.TrimPrefix(r.ID, "app:"), ".desktop")
	}
	rules := []func(Result) bool{
		func(r Result) bool { return stem(r) == appID },
		func(r Result) bool { return r.WMClass != "" && strings.EqualFold(r.WMClass, appID) },
		func(r Result) bool { return strings.EqualFold(stem(r), appID) },
		func(r Result) bool {
			s := stem(r)
			i := strings.LastIndexByte(s, '.')
			return i >= 0 && strings.EqualFold(s[i+1:], appID)
		},
		func(r Result) bool {
			return len(r.Run.Argv) > 0 && strings.EqualFold(filepath.Base(r.Run.Argv[0]), appID)
		},
	}
	for _, rule := range rules {
		for _, r := range apps {
			if r.Kind == KindApp && rule(r) {
				return r, true
			}
		}
	}
	return Result{}, false
}
