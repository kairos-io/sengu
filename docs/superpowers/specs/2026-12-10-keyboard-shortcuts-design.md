# Keyboard shortcuts page in Sengu System — design

Status: written 2026-12-10. The user said "keep going, push when done", so
every call below is mine; each is marked as such.

## Why

The window-switcher design left "changing the keys" out of scope and named a
"Keyboard shortcuts" page in Sengu System as the next project. Today the keys
are visible only in `sengu-help` (Super+F1) and the Welcome flow's Shortcuts
page, and a user who wants a key of their own must edit the desktop's config
by hand, which on sway, i3 and niri means copying the whole system config
(`~/.config/<desktop>/config` replaces `/etc/...`) and losing every later
change Sengu makes to it.

## Goals

- One place to see every shortcut of the running desktop, searchable.
- Add, change and remove **your own shortcuts**: a key combination that runs a
  command. Per user, no administrator rights, applied at once.
- Never break the desktop's own keys, and never ask a user to edit a config.

## Non-goals

- Changing or turning off the desktop's built-in keys (my call). i3 has no
  `unbindsym`, so it cannot be done the same way on all four desktops; the
  sheet stays the system's.
- Editing on COSMIC (my call): COSMIC Settings already has a shortcut editor,
  and COSMIC keeps its bindings upstream. The page lists the sheet and opens
  `cosmic-settings keyboard` (the Keyboard page, which links to its
  shortcuts).
- The server and agent editions: no desktop, no page.

## What the user sees

Sidebar: **Keyboard shortcuts** (`PageShortcuts`, id `shortcuts`, after Look
& feel). It works on the live desktop too (user files only).

- Heading "Keyboard shortcuts", a search field, then the sheet
  (`/usr/share/sengu/shortcuts.txt`) grouped by section, each row the keys as
  caps and the description. The search matches the keys and the description,
  case-insensitively.
- **YOUR SHORTCUTS** (sway, i3, niri): one row per custom shortcut (name,
  keys, command) with Change… and Remove, and an **Add shortcut…** button. The
  dialog has Name, Command and a **Keys** box: click it, press the
  combination; it shows the caps. Save is off until all three are set and the
  keys are free.
- COSMIC: in place of YOUR SHORTCUTS, one line and an **Open COSMIC
  Settings** button.

## Rules (my calls)

- A combination needs at least one of Super, Ctrl or Alt, plus one non-modifier
  key; Shift alone is not enough. F keys and Print follow the same rule, so no
  custom key steals a plain F key from apps.
- A combination is refused when the desktop already binds it (in its default
  mode) or another custom shortcut has it. The message names the existing
  use when the sheet has it ("Used by the desktop: Open a terminal"), else
  "Used by the desktop".
- Command: one line, run through `sh -c`. No newline, at most 1024 bytes.
  Name: one line, at most 80 characters.
- At most 50 custom shortcuts.

## Where it is kept

- The list: `$XDG_CONFIG_HOME/sengu/shortcuts.tsv`, one shortcut per line:
  `COMBO<TAB>NAME<TAB>COMMAND`, COMBO in the canonical form below. Written to
  a temporary file and renamed. A line that does not parse is kept out of the
  page and the generated file, and logged.
- The canonical combo: modifiers in the order `Super`, `Ctrl`, `Alt`, `Shift`,
  then the xkb keysym name of the key, joined with `+`, letters lower case:
  `Super+Shift+t`, `Ctrl+Alt+Delete`, `Super+grave`, `Super+F5`.
- The desktop's file (`pkg/shortcuts`, pure Go, shared by Sengu System and
  `sengu`). Each key runs a fixed helper, `sengu shortcut run COMBO`; the
  user's command is never in the desktop's config. sway and i3 parse an
  `exec` string twice (when they read the config and when the key is
  pressed), so a `"` in the command broke, and they expand their own
  `$variables` in it. The canonical combo holds only `[A-Za-z0-9_+]` and
  needs no quoting anywhere.
  - sway: `~/.config/sway/sengu-shortcuts.conf`, included by
    `/etc/sway/config` after `sengu-scale.conf` (a missing file is skipped).
    Lines `bindsym Mod4+Shift+t exec sengu shortcut run Super+Shift+t`. Then
    `swaymsg reload`.
  - i3: `~/.config/i3/sengu-shortcuts.conf`, included by `/etc/i3/config`
    as its last line. i3 skips a missing include; `/usr/bin/start-desktop`
    still creates the empty file (and its folder) before starting i3, which
    does no harm. Lines
    `bindsym Mod4+Shift+t exec --no-startup-id sengu shortcut run Super+Shift+t`.
    Then `i3-msg reload`.
  - niri: `~/.config/niri/sengu-shortcuts.kdl`, `include optional=true` as
    the last include of `/etc/niri/config.kdl`; one `binds { }` block,
    lines `Super+Shift+T { spawn "sengu" "shortcut" "run" "Super+Shift+t"; }`
    with `Super` written as `Super` (niri's own name; `Mod` would follow the
    nested-session rule). niri reloads it by itself.
- `sengu shortcut run COMBO` reads the list, finds the line with that
  combo and starts `/bin/sh -c COMMAND` detached (its own session, its
  streams on `/dev/null`, not waited for), then exits 0. An unknown combo or
  no list: a message on stderr, exit 1. The command is exactly what the
  user typed.
- `shortcuts.Sync` writes the file from the shortcuts whose combo the
  desktop does not bind (`bindings.txt`), only when its content differs from
  what is on disk (with nothing to bind, a missing or empty file is current),
  and reloads (sway, i3) only after a write. The page calls it on each save
  and each time it is shown; the tray runs it at login
  (`sengu shortcut sync`, for the flavor in `/etc/sengu/release`; COSMIC, the
  server and the agent do nothing). So after a change of desktop, or a hand
  edit of the file, the next login or visit to the page writes it again.
- A shortcut whose combo the desktop now binds (it was free on the desktop
  the user left) stays in the list but is left out of the file, and its row
  says "This desktop uses these keys. Change them to use this shortcut."
- A failed reload is shown on the page ("Saved. The desktop did not reload
  its config: …"); the shortcut works from the next login.

## The desktop's own bindings

`tools/gen-shortcuts.py` already reads every binding of sway, i3 and niri. It
also writes `usr/share/sengu/bindings.txt` per variant: every combination
bound in the default mode, one per line, in the canonical form, sorted and
unique, including bindings with no `help:` comment, and `--check` checks it
the same way. `Page_Up` and `Page_Down` (niri's spelling) are written `Prior` and
`Next`, the names the page's capture makes. COSMIC gets none (no editing). Sengu System reads it to refuse
taken keys, and matches a taken key to a sheet row by the same canonical form
where it can.

## Keys from Gio to keysyms

The Keys box takes a `key.Event` with the modifiers Gio reports and maps
`key.Name` to the keysym: letters and digits as is (letters lower case),
`F1`…`F12`, the arrows to `Left Right Up Down`, `⏎`/Enter to `Return`,
`Space` to `space`, `⌫` to `BackSpace`, `⌦` to `Delete`, `Tab`, `Home`,
`End`, `PageUp`/`PageDown` to `Prior`/`Next`, Print, and the punctuation
`` ` - = [ ] \ ; ' , . / `` to `grave minus equal bracketleft bracketright
backslash semicolon apostrophe comma period slash`. Any other key is refused
("This key cannot be used"). Esc cancels the capture. The desktop grabs its
own keys before the window sees them, so a taken combination usually never
arrives; the bindings check covers the rest.

## Approaches considered

- **A. A Sengu list plus a generated include per desktop (chosen).** One
  model, three small writers, the system config stays the system's.
- **B. Edit the user's copy of the full config.** Breaks every later Sengu
  change to the config. Rejected.
- **C. A sengu-owned key daemon (one grab for all desktops).** A new
  long-running process and an X11/Wayland grab story per desktop. Rejected as
  far larger than the need.

## Tests

- `tools/test_gen_shortcuts.py`: bindings.txt for each config form (bindsym,
  bindcode 49, niri `Mod`, modes excluded), `--check` catching a stale file.
- Go, `cmd/sengu-system/`: the list file round trip and bad lines, the
  canonical combo and the Gio mapping, the rules (modifier, taken, duplicate,
  limits), the page's search, its sync when shown and the taken-key warning,
  and goldens `testdata/shortcuts-*.png` (sway with two custom rows, the
  dialog with a taken key, a saved shortcut whose keys the desktop took,
  COSMIC).
- Go, `pkg/shortcuts/`: the list file, each desktop writer's output (golden
  strings, no user text in any of them), Sync (write and reload only on a
  change, taken keys left out, the empty list). `cmd/sengu/shortcut_test.go`:
  a command with `"`, `$mod`, `;`, `,` and `\` reaches `sh` byte for byte
  (a fake `sh` that writes its argv), the real `sh` runs it, an unknown
  combo, and `sync` per flavor.
- `test/shortcuts/check-shortcuts.sh --repo` (CI): the include lines in the
  three configs, the i3 `start-desktop` touch (harmless), bindings.txt present for the
  three variants and absent for COSMIC.

## Docs

AGENTS.md feature row "Keyboard shortcuts page"; `site/guide/` section
"Your own keyboard shortcuts" in `look-and-feel.md` (or the page that lists
Sengu System's pages, `sengu-system.md`, which links to it); it and es
translations for the new strings.
