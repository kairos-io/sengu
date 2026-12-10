# Keyboard Shortcuts Page Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A "Keyboard shortcuts" page in Sengu System that lists the desktop's shortcuts and lets each user add their own key → command shortcuts on sway, i3 and niri.

**Architecture:** `tools/gen-shortcuts.py` also writes a canonical list of every bound key per variant (`bindings.txt`). Sengu System keeps the user's shortcuts in `$XDG_CONFIG_HOME/sengu/shortcuts.tsv` and, on every save, writes one include file per desktop that the system config already includes, then reloads the desktop.

**Tech Stack:** Python 3 (generator), Go + Gio (`pkg/guikit`), shell checks.

**Spec:** `docs/superpowers/specs/2026-12-10-keyboard-shortcuts-design.md`

## Global Constraints

- Canonical combo: modifiers in the order `Super`, `Ctrl`, `Alt`, `Shift`, then the xkb keysym name, joined by `+`; a single letter key is lower case (`Super+Shift+t`, `Super+grave`, `Ctrl+Alt+Delete`, `Super+F5`, `Super+Return`).
- List file: `$XDG_CONFIG_HOME/sengu/shortcuts.tsv` (fallback `~/.config`), lines `COMBO<TAB>NAME<TAB>COMMAND`, written to a temp file and renamed, mode 0600.
- Desktop files: sway `~/.config/sway/sengu-shortcuts.conf`; i3 `~/.config/i3/sengu-shortcuts.conf`; niri `~/.config/niri/sengu-shortcuts.kdl`. COSMIC: none (read-only page plus "Open COSMIC Settings" running `cosmic-settings keyboard`).
- sway line: `bindsym Mod4+Shift+t exec "CMD"`; i3 line: `bindsym Mod4+Shift+t exec --no-startup-id "CMD"`; niri: one `binds {` block, lines `    Super+Shift+T { spawn "sh" "-c" "CMD"; }` (niri key names: letters upper case, keysyms as xkb names otherwise). Modifiers in sway/i3 lines: `Mod4`, `Ctrl`, `Mod1`, `Shift`. Escaping in all three: `\` → `\\`, then `"` → `\"`. Each file starts with `# Written by Sengu System from ~/.config/sengu/shortcuts.tsv. Do not edit.` (`//` for KDL).
- Reload: sway `swaymsg reload`, i3 `i3-msg reload`, niri nothing.
- Rules: at least one of Super/Ctrl/Alt plus one non-modifier key; refused when in `/usr/share/sengu/bindings.txt` or used by another custom shortcut; name 1–80 chars one line; command 1–1024 bytes one line; at most 50 shortcuts.
- Page id `shortcuts` (`PageShortcuts`), title "Keyboard shortcuts", placed after `PageLook` in `Pages`; not in `liveOnly`. Hidden on server/agent like other desktop pages (the app is not on them anyway).
- Strings through `i18n.T`/`i18n.Tf` in the `sengu-system` domain, with it and es translations.
- Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Never `git stash`. `set -o pipefail` with pipes.

## Review Focus

- A command with `"`, `\`, `;` or `,` must run exactly as typed on all three desktops.
- A key the desktop already uses (including ones without a `help:` comment, and the bindcode 49 key) must be refused.
- A broken or hand-edited `shortcuts.tsv` must not crash the page or write a broken desktop file.
- i3 must start for a user who never opened the page (missing include file).
- A failed `swaymsg`/`i3-msg reload` (not running under that desktop) must still save and say so.

---

### Task 1: Bindings list, includes and repo check

**Files:**
- Modify: `tools/gen-shortcuts.py`, `tools/test_gen_shortcuts.py`
- Create: `rootfs/{sway,i3,niri}/usr/share/sengu/bindings.txt` (generated)
- Modify: `rootfs/sway/etc/sway/config` (after the `sengu-scale.conf` include), `rootfs/i3/etc/i3/config` (last line), `rootfs/niri/etc/niri/config.kdl` (last include), `rootfs/i3/usr/bin/start-desktop`
- Create: `test/shortcuts/check-shortcuts.sh`; Modify: `.github/workflows/ci.yml` (a step next to `check-switcher.sh --repo`)
- Check: `Dockerfile.agent` — if it deletes per-variant shortcut sheets or edits the i3 config, keep it working (the include line stays harmless on agent).

**Interfaces — Produces:** `/usr/share/sengu/bindings.txt` on sway, i3, niri: sorted unique canonical combos, one per line, after two `#` header lines. Not on COSMIC.

- [ ] **Step 1:** Tests in `test_gen_shortcuts.py`: `test_bindings_sway` (bindsym `$mod+Shift+q` → `Super+Shift+q`, `$mod+Return` → `Super+Return`, bindcode `Mod1+49` → `Alt+grave`, a binding with no `help:` is listed, a binding inside a `mode "resize" {}` block is not), `test_bindings_niri` (`Mod+Shift+Slash` → `Super+Shift+slash`, `Alt+Tab` → `Alt+Tab`, `XF86AudioMute` → `XF86AudioMute`), `test_bindings_check_stale` (`--check` exits 1 when bindings.txt differs). Run `python3 -m unittest tools/test_gen_shortcuts.py`: FAIL.
- [ ] **Step 2:** Implement in `gen-shortcuts.py`: a canonical form function and writing `usr/share/sengu/bindings.txt` for sway, i3, niri in the normal and `--check` paths. Keysym names keep their xkb spelling (`Return`, `BackSpace`, `Print`, `space`, `slash`, `grave`, `XF86…`); a single letter is lower case; `Mod`/`Mod4`/`$mod` → `Super`, `Mod1`/`Alt` → `Alt`, `Control`/`Ctrl` → `Ctrl`. Run the generator, tests PASS, `--check` passes.
- [ ] **Step 3:** Add the three include lines with a comment each (as the existing `sengu-scale` ones): sway `include ~/.config/sway/sengu-shortcuts.conf`; i3 `include ~/.config/i3/sengu-shortcuts.conf`; niri `include optional=true "~/.config/niri/sengu-shortcuts.kdl"`. In i3's `start-desktop`, before the `exec` lines: `mkdir -p "$HOME/.config/i3" && [ -e "$HOME/.config/i3/sengu-shortcuts.conf" ] || : > "$HOME/.config/i3/sengu-shortcuts.conf"` written so a failure never stops the session.
- [ ] **Step 4:** `test/shortcuts/check-shortcuts.sh --repo`: asserts the three include lines, the i3 touch before `exec i3`, bindings.txt for sway/i3/niri non-empty and containing `Super+Return` (sway, i3) / a niri `Super+` entry, no bindings.txt for cosmic, and `gen-shortcuts.py --check`. Wire into ci.yml. Run it: PASS. If `sway -C -c rootfs/sway/etc/sway/config` or `i3 -C` are available locally, also validate.
- [ ] **Step 5:** Commit `feat(shortcuts): list every bound key and include the user's shortcuts`.

### Task 2: The shortcuts model (pure Go in cmd/sengu-system)

**Files:**
- Create: `cmd/sengu-system/shortcuts.go`, `cmd/sengu-system/shortcuts_test.go`

**Interfaces — Produces:**
```go
type Shortcut struct{ Combo, Name, Command string }
type SheetRow struct{ Section, Keys, Action string }
func ParseSheet(r io.Reader) ([]SheetRow, error)           // same format as sengu-welcome's ParseShortcuts, keeps the section
func LoadShortcuts(path string) ([]Shortcut, []string)       // shortcuts, warnings for bad lines (skipped)
func SaveShortcuts(path string, list []Shortcut) error        // temp file + rename, 0600, makes the dir
func ComboFromKey(name key.Name, mods key.Modifiers) (string, error) // Gio → canonical; errors: errNeedModifier, errBadKey
func ComboLabel(combo string) string                        // "Super + Shift + T" for the UI
func CheckShortcut(s Shortcut, list []Shortcut, self int, taken map[string]bool) error // self: index being edited or -1
func LoadTaken(path string) map[string]bool                 // bindings.txt; missing file → empty map
func DesktopFile(flavor string, list []Shortcut) (path string, content string, ok bool) // path relative to $HOME; ok=false on cosmic/other
func ApplyShortcuts(home, flavor string, list []Shortcut, run func(name string, args ...string) error) error // writes DesktopFile, then reload; returns errReload-wrapped error when only the reload failed
```
Error sentences (i18n-marked): "Use at least one of Super, Ctrl or Alt.", "This key cannot be used.", "Used by the desktop.", "Used by your shortcut %s.", "Give the shortcut a name.", "The name is too long.", "Type a command.", "The command is too long.", "The name and command must be one line.", "You have the most shortcuts allowed (50).".

- [ ] **Step 1:** Tests: `TestComboFromKey` (table: `"T"`+Super|Shift → `Super+Shift+t`; `"5"`+Ctrl|Alt → `Ctrl+Alt+5`; `key.NameReturn`+Super → `Super+Return`; `key.NameSpace`+Super → `Super+space`; `key.NameLeftArrow` → `Left`; `key.NamePageUp` → `Prior`; `` "`" `` → `grave`; `"F5"`+Super → `Super+F5`; `"T"` no mods → errNeedModifier; `"T"`+Shift only → errNeedModifier; an unmapped name → errBadKey). Gio's `ModSuper`, `ModCtrl`, `ModAlt`, `ModShift`. `TestComboLabel`. `TestLoadSaveRoundTrip` (tabs, a bad line skipped with a warning, mode 0600). `TestCheckShortcut` (each error, editing itself is not a duplicate). `TestDesktopFileSway/I3/Niri` (exact golden strings, a command `echo "a\b"; ls, x` escaped as specified, niri key `Super+Shift+T`, `Super+grave`, `Ctrl+Alt+Delete`). `TestDesktopFileCosmic` (ok=false). `TestApplyShortcuts` (file written under a temp home, run called with `swaymsg reload` / `i3-msg reload`, none for niri; a run error still leaves the file and returns an error that `errors.Is(err, errReload)`; an empty list writes a file with only the header). Run `go test -tags nox11,novulkan -run 'Combo|Shortcut|DesktopFile' ./cmd/sengu-system/`: FAIL.
- [ ] **Step 2:** Implement. Run the tests: PASS. `gofmt`, `go vet -tags nox11,novulkan ./cmd/sengu-system/`.
- [ ] **Step 3:** Commit `feat(system): keep and apply the user's keyboard shortcuts`.

### Task 3: The page, its goldens, i18n

**Files:**
- Create: `cmd/sengu-system/page_shortcuts.go`, `cmd/sengu-system/page_shortcuts_test.go`, `cmd/sengu-system/page_shortcuts_screenshot_test.go`, goldens `cmd/sengu-system/testdata/shortcuts-*.png`
- Modify: `cmd/sengu-system/args.go` (`PageShortcuts = "shortcuts"`, in `Pages` after `PageLook`, `Title()` "Keyboard shortcuts"), `ui.go` icon map (reuse an existing guikit icon, e.g. `guikit.IconDesktop`, unless guikit has a keyboard icon), the launcher's page list if Sengu System's pages are listed there (grep `pkg/launcher` for `"compatibility"`), `pkg/i18n/po/sengu-system/{it,es}.po`, `cmd/sengu-system` usage/help text listing pages, `cmd/sengu/` `sengu system` page validation if it lists names (grep for `"compatibility"`).

**Interfaces — Consumes:** Task 2's functions. Sheet path `/usr/share/sengu/shortcuts.txt`, bindings `/usr/share/sengu/bindings.txt`, as package variables so tests replace them.

- [ ] **Step 1:** Tests (`page_shortcuts_test.go`, following `page_updates_bootmenu_test.go`'s way of driving a page): the sheet grouped by section; the search filters by keys and description case-insensitively; on sway, Add opens the dialog, a captured key event fills the Keys box, a taken combo shows "Used by the desktop." and Save stays off, a valid one saves the tsv and writes `~/.config/sway/sengu-shortcuts.conf` (temp HOME and XDG_CONFIG_HOME, a fake run hook); Remove deletes the row after a confirmation; on cosmic there is no YOUR SHORTCUTS and the button runs `cosmic-settings keyboard`; a reload failure shows "Saved. The desktop did not reload its config: …". Run: FAIL.
- [ ] **Step 2:** Implement the page per the spec's "What the user sees": heading, search field (`guikit.Field`), sections with caps (reuse how sengu-welcome draws key caps if guikit has it; otherwise `u.caps`/mono text), YOUR SHORTCUTS group with `guikit.ActionRow` rows (Change…, Remove), Add shortcut… button, the dialog (Name, Command, Keys capture box: focused → takes the next `key.Event` Press with a non-modifier name; Esc cancels capture). Load on `Shown()`. All file writes and the reload through `u.async`.
- [ ] **Step 3:** Screenshot tests modeled on `page_updates_channel_screenshot_test.go`: `shortcuts-sway.png` (two custom rows), `shortcuts-dialog-taken.png`, `shortcuts-cosmic.png`. Generate with `-update`, look at each PNG, then run without `-update`: PASS. Add the screenshot test to ci.yml only if the other page goldens have their own steps (follow the existing pattern).
- [ ] **Step 4:** Translations: add every new msgid to it.po and es.po; run `go run ./tools/i18n check`: PASS. Run the whole package: `go test -race -tags nox11,novulkan ./cmd/sengu-system/...` PASS; `gofmt -l` empty.
- [ ] **Step 5:** Commit `feat(system): Keyboard shortcuts page`.

### Task 4: Docs

**Files:** `AGENTS.md`, `site/guide/sengu-system.md` and/or `site/guide/look-and-feel.md` (or `desktops.md`, wherever keyboard shortcuts are explained: grep `site/guide` for `Super+F1`), `site/check.py` run.

- [ ] **Step 1:** AGENTS.md: a "Keyboard shortcuts page" row after "Window switcher on Alt+Tab" (what, files, the four desktops, tests, not on server/agent), `shortcuts` in the Sengu System row's page list and in `sengu system [PAGE]`. Guide: a section "Your own keyboard shortcuts" (open Sengu System › Keyboard shortcuts, Add shortcut…, press the keys, the rule about Super/Ctrl/Alt, COSMIC uses COSMIC Settings).
- [ ] **Step 2:** `python3 site/build.py` (or the documented build) and `python3 site/check.py`: PASS.
- [ ] **Step 3:** Commit `docs: the Keyboard shortcuts page`.
