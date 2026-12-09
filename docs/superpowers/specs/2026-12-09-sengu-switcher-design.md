# The Sengu switcher: Alt+Tab with big icons and window previews

Status: design, look picked (2026-12-09): "D · Hybrid" of the mock-ups.
Not built.
Mock-ups: the canvas "Sengu window switcher — mocks"
(https://claude.ai/artifact/AtmDrzQqLp9r81KEe3ZhUJ), board D; boards A, B
and C are the directions it mixes.

## Why

Alt+Tab is the first key a newcomer presses, and today each variant answers
differently: nothing on sway and i3, Noctalia's switcher on niri
(`rootfs/niri/etc/niri/config.kdl`, `noctalia msg window-switcher hold`),
cosmic-launcher's plain list on COSMIC (COSMIC's `WindowSwitcher` system
action, `cosmic-launcher alt-tab`). The user wants it "like macOS", at
"product level quality": one switcher that looks and behaves the same on
all four desktops (option A of the scope question: every variant, replacing
Noctalia's and COSMIC's).

## What the user picked

**D · Hybrid** (they liked A, B and C and asked for a mix):

- One panel in the middle of the screen, the Sengu Launcher's surface
  (rounded, translucent, shadowed, `pkg/guikit` palette).
- **Top row: big app icons** (A): one tile per app, most recently used
  first, small dots under each for its open windows (up to three), the
  selected app's name and "N windows" under the row.
- **Bottom row: the selected app's windows as previews** (B): one card per
  window with a picture of the window, its title and its workspace
  ("Workspace 2"). The previews follow the app selection.
- Windows can be selected, not only apps: the selection is either on an app
  (Alt release focuses that app's most recent window) or on one window
  (Alt release focuses that window).
- A hint line under the previews: Tab app, ↓ or ` windows, ← → window,
  W close, Q quit app.

## Goals

1. Alt+Tab shows the switcher on sway, i3, niri and COSMIC: the same window,
   keys and order (AGENTS.md: every variant has the same feature set).
2. It feels instant: a quick Alt+Tab (released before ~120 ms) switches to
   the previous app without drawing anything; a held Alt+Tab has the panel
   on screen within 100 ms of its first frame being due (the quick-tap
   threshold, 120 ms after the key) on a typical laptop. No Tab press is
   lost, and releasing Alt is never missed (no switcher left stuck open).
3. Windows on every workspace are listed; focusing one switches to its
   workspace (and output) and brings it back if minimised.
4. Previews where the desktop allows them, a dignified fallback where it
   does not (see Previews).
5. It looks like Sengu: the launcher's panel, Conflux icons through the
   launcher's icon code, Sengu night and day palettes, the COSMIC theme on
   COSMIC; Italian and Spanish like the other Gio programs.

## Non-goals

- Live previews of windows on hidden workspaces on sway, niri and i3 (see
  Previews; it needs sway 1.12 and a PipeWire client for niri, a later
  step).
- Changing the key. Alt+Tab is fixed in this change. The user wants keys
  customisable from Sengu System; that is the next project ("Keyboard
  shortcuts" page), and the switcher's keys will be one of its rows.
- Super+Tab, an overview or Exposé mode, search by typing in the switcher.
- A per-monitor list: every window of every output is listed; the panel
  shows on the output that has the focused window.

## Anti-goals (it fails even if it "works")

- A flash of the panel on a quick Alt+Tab.
- A switcher stuck on screen because the Alt release went to another
  window, or a Tab that goes to the app behind.
- The switcher, the Sengu Launcher or panels and docks listed as windows.
- Window pictures written to disk: previews stay in memory and die with the
  window or the session (they can hold passwords, mail, messages).
- A second look on one desktop (Noctalia's or cosmic-launcher's switcher
  still reachable on Alt+Tab).

## Approaches considered

1. **One Sengu switcher on all four desktops (picked).** A resident Gio
   program like the launcher, with a backend per desktop for the window
   list and the pictures. One look everywhere; the COSMIC backend costs the
   most (Wayland protocols).
2. **Sengu switcher on sway and i3 only**, Noctalia's on niri and
   cosmic-launcher's on COSMIC. Faster, but three looks; rejected by the
   user.

Previews, within approach 1:

1. **Ship now, live where the desktop allows, snapshots elsewhere
   (picked, the user took the recommendation).**
2. Live previews everywhere first: bump sway to 1.12 (wlroots 0.20; cage
   builds the same wlroots, so the installer moves too) and add a PipeWire
   client for niri's window screencast. Longer and riskier before anything
   ships; i3 stays on snapshots anyway.

## Behaviour

### Keys

| Key | Does |
|---|---|
| Alt+Tab | Opens with the **previous** app selected (MRU index 1). Each further Tab moves to the next app. |
| Alt+Shift+Tab | Opens on the least recent app; then moves back. |
| ← → | Previous and next app; in the window row, previous and next window. |
| ↓ or ` | Into the window row (the selected app's most recent window, or the next one when already there). |
| ↑ | Back to the app row. |
| Alt+` (switcher closed) | Opens with the current app's windows row active, on its second most recent window: cycles the windows of one app. |
| W | Closes the selected window. On the app row it does nothing. |
| Q | Quits the selected app: closes all its windows. The tile stays until its last window is gone. |
| Esc | Cancels: the window focused before the session gets the focus again once the panel is hidden (niri hands it to another window when the panel unmaps), unless it was closed in the session. Esc and Hide do, after the window reports it unmapped; the panel losing the keyboard does not (focus moved on purpose). A click on another window in the few milliseconds before the restore is overridden. |
| Alt released | Focuses the selection and hides the panel. |
| Mouse | Hover selects; click focuses at once. |

A quick tap: when Alt is released before the panel's first frame is due
(~120 ms after the first Alt+Tab), the switcher focuses the selection
without ever mapping the panel.

**The ` key is the key above Tab** (our call, as macOS does it), not the
character: Italian keyboards have no ` there and Spanish has it as a dead
key. sway and i3 bind it by keycode (`bindcode Mod1+49`); niri and COSMIC
bind by keysym, so the builder checks whether they accept a keycode and,
where they do not, binds `grave` and the layout's own keysym of that key
for the shipped layouts (it, es: `backslash`, `masculine`) and records the
result here. Inside the panel the switcher matches the key by its
hardware code, not its character; the hint line shows the layout's own
symbol of that key.

Result (Task 9, read from upstream source at the versions the image
builds, not in a session): **neither accepts a keycode**, so both bind
`grave`, `backslash` and `masculine` with Alt.

- **niri v26.04** (`NIRI_VERSION` in the Dockerfile): `Key::from_str` in
  `niri-config/src/binds.rs` takes the last `+` part as a mouse or wheel
  trigger name or else as a keysym name (`keysym_from_name`,
  case-insensitive); `Trigger` has a `Keysym` variant and no keycode one.
  `find_bind` in `src/input/mod.rs` matches `Trigger::Keysym` of the
  event's `raw_latin_sym_or_raw_current_sym()` (the unshifted keysym of
  the key, or the first Latin one across the configured layouts), so
  `Alt+backslash` fires on the Italian key above Tab and `Alt+masculine`
  on the Spanish one. niri 26.04 also has its own recent-windows switcher
  on by default (`niri-config/src/recent_windows.rs`: Alt+Tab, Alt+grave
  and the same with Mod); general binds win over it
  (`make_binds_iter`), and `rootfs/niri/etc/niri/config.kdl` turns it off
  (`recent-windows { off }`) so Super+Tab does not open a second switcher.
- **COSMIC epoch-1.11.0**: cosmic-comp pins cosmic-settings-config at
  pop-os/cosmic-settings-daemon `e37160f14d1e` (its `Cargo.lock`), whose
  `Binding` has a `keycode: Option<u32>` field next to `key`, but
  cosmic-comp's `src/input/mod.rs` never reads it: a shortcut matches only
  when `binding.key` is `Some` and equals one of the event's `raw_syms()`
  or its `raw_latin_sym_or_raw_current_sym()`, and a binding whose `key`
  is `None` is treated as a modifier-only binding. A keycode-only
  `(modifiers: [Alt], keycode: 49)` would therefore fire on a bare Alt
  release. The Dockerfile adds three `defaults` lines instead:
  `(modifiers: [Alt], key: "grave" | "backslash" | "masculine"):
  Spawn("sengu switcher app-windows")`, each guarded to appear once.
  COSMIC's `keybindings.ron` also binds Super+Tab and Super+Shift+Tab to
  the same two system actions, so they now run the Sengu switcher too;
  with Alt up when the panel takes the keyboard, it switches at once to
  the previous app, as a quick Alt+Tab does.

The cost of binding by keysym: on a US layout Alt+\ (the key above
Enter) also opens the windows row, and on any layout whose key above Tab
is none of the three (German: `asciicircum`), Alt+` does nothing on niri
and COSMIC; inside the panel the key still works (matched by keycode,
Gio patch 0004).

### Order and grouping

- Apps are grouped by app ID (Wayland `app_id`, X11 `WM_CLASS` instance;
  Flatpak IDs as they come). Order: most recent focus first, kept by the
  switcher itself from the desktop's focus events since the daemon started;
  windows the switcher has never seen focused follow, in the desktop's own
  order.
- The focused app is first in the row, the selection starts on the second.
- Windows inside an app: most recent first.
- Excluded: the switcher and the Sengu Launcher (`sengu-launcher`); Sengu
  Welcome and Sengu System are listed like any window. Layer-shell surfaces (panels, docks, Noctalia) are not
  toplevels and never appear.
- **sway and i3 scratchpad windows are listed** (our call: they are what
  those desktops have for "minimised", and a hidden window that vanishes
  from Alt+Tab is lost). Focusing one shows it as a floating window
  (`[con_id=N] scratchpad show` when it is in the scratchpad, `focus`
  otherwise) and it stays out of the scratchpad, as `scratchpad show` does
  by hand. Its card has no live picture, only its last snapshot or the icon.
  COSMIC's minimised windows are listed and restored on focus.
- Many apps: tiles shrink from 84 px toward 56 px, then the row scrolls with
  the selection; previews keep their size and the row scrolls likewise.

### Previews

Each card shows, in order of preference:

1. **A live picture** taken when the switcher opens.
2. **The last snapshot** of that window, taken the last time it was on
   screen.
3. **The app's icon**, large, on the card's background (a window never seen
   on screen since the daemon started).

What each desktop gives today:

| Desktop | Live picture of any window | Live picture of windows on screen |
|---|---|---|
| COSMIC (cosmic-comp 1.11) | yes: `ext-image-copy-capture-v1` with toplevel sources (`ext-foreign-toplevel-image-capture-source`), as COSMIC's own workspaces view uses | yes |
| sway 1.10.1 (wlroots 0.18) | no (toplevel capture arrives in sway 1.12) | yes: `wlr-screencopy` of the output, cropped to the window's rectangle from the sway IPC tree |
| niri 26.04 | no protocol for it (its `org.gnome.Mutter.ScreenCast` `RecordWindow` is a PipeWire stream: out of scope) | yes: `wlr-screencopy` of the output, cropped to the window's rectangle (tiled windows need `patches/niri/0002-sengu-tile-pos-in-workspace-view.patch`: stock 26.04 gives a position only to floating windows, found in the booted check) |
| i3 (XLibre, no compositor) | no | yes: the root window's pixels (`XGetImage` or XShm), cropped to the window |

**The panel never waits for a picture** (our call). It maps at once with
the best picture it already has (last snapshot, else the icon); a capture
started when the switcher opens replaces a card's picture when it lands.
So `Capture` is asynchronous and the model takes picture updates while the
panel is open; the panel's time goal holds on any screen size.

Snapshots on sway, niri and i3 are taken when the switcher opens (before
the panel maps, so it is not in the picture) and, debounced to at most once
a second, when the focus or the workspace changes. Pictures are scaled down
at capture to the card's size at the output's scale (about 416 px wide at
2×), kept in memory only, dropped when the window closes. An occluded or
partly off-screen window on these desktops gets its picture only from
moments when it was on top; the builder may skip a capture of a window
whose rectangle another floating window covers. COSMIC, which pictures any
window live, captures only when the switcher opens: a capture on each
focus change would render every window offscreen each time.

### Look

As board D: the launcher's panel (`panelRadius`, the ring shadow, 0.97
alpha surface on the transparent build), Inter, the selection ring in the
theme accent (cream), dots in `subtext`. On i3 the stock Gio build is
opaque and square, as the launcher is there. Day and night palettes from
the portal's `color-scheme` on sway, i3 and niri, the COSMIC theme on
COSMIC, as the launcher picks them.

## Architecture

- **`cmd/sengu-switcher/`** (Gio over `pkg/guikit`): the window and the
  keys. A resident daemon started hidden with the session, as the launcher
  is (`--daemon`; `exec` in sway, `exec --no-startup-id` in i3,
  `spawn-at-startup` on niri, `/etc/xdg/autostart` on COSMIC), owning the
  session bus name `io.kairos.SenguSwitcher1` with methods `Next`,
  `Previous`, `AppWindows` (the Alt+` entry) and `Hide`. Its own binary,
  not inside `sengu-launcher`: the two do not share a window or state, and
  one crashing must not take the other down.
- **`sengu switcher [next|previous|app-windows|hide]`** (`cmd/sengu/`): the
  key bindings call it; it calls the bus with `FlagNoAutoStart` and a short
  timeout and, when nobody owns the name, starts the daemon detached and
  retries, as `sengu launcher` does (reuse that code). On failure it exits
  non-zero and does nothing else (no fallback switcher).
- **`pkg/switcher/`** (pure Go): the model (apps, windows, MRU, selection,
  the key state machine, quick-tap timing), and the `Backend` interface:
  list windows, subscribe to changes and focus, focus, close, and
  `Capture`. Tested without a desktop.
- **Backends:**
  - **sway and i3:** the i3 IPC protocol (same socket protocol, `SWAYSOCK`
    or `I3SOCK`): `get_tree`, `subscribe` to `window` and `workspace`
    events, `[con_id=N] focus`, `[con_id=N] kill`; pure Go.
  - **niri:** `$NIRI_SOCKET` JSON: `Windows`, `EventStream`, `FocusWindow`,
    `CloseWindow`; pure Go.
  - **COSMIC:** Wayland protocols `ext-foreign-toplevel-list-v1`,
    `zcosmic_toplevel_info_v1` (app ID, title, workspace, state, which
    toplevel is activated) and `zcosmic_toplevel_manager_v1` (activate,
    close), plus capture. Builder's choice between a Go Wayland client and
    a small Rust helper in the `applets/` workspace built on
    cosmic-client-toolkit (which already wraps these protocols and
    capture), talking JSON lines to the switcher over stdin and stdout;
    the recommendation is the Rust helper, since that workspace already
    builds against COSMIC's pinned libcosmic and cctk.
  - **Capture:** COSMIC through the same helper; sway and niri a small
    `wlr-screencopy` client (shm buffers; Go Wayland client or C via cgo,
    builder's choice); i3 through Xlib, which the X11 build already links.
- **Alt release.** The switcher's window has the keyboard while it shows,
  so the release arrives as a key event. Two cases need care, and the
  builder must prove both in a booted VM on each desktop:
  1. Alt released before the window gets keyboard focus. On focus the
     switcher reads the current modifier state (Wayland `wl_keyboard.
     modifiers` on enter, X11 `XQueryKeymap`); if Alt is not down, it
     commits at once. Gio does not expose this today: a third Gio patch
     (`patches/gio/0003-...`, applied in the same way as 0001 and 0002, the
     stock build on i3 handling it through a small X11 call of its own) is
     expected.
  2. The quick tap with no window mapped at all: the bus call starts a
     timer; the compositor binding of the Alt release is not available on
     every desktop, so the daemon maps the window with zero opacity at once
     (the launcher's persistent, prewarmed window) to receive the release,
     and draws the panel only after ~120 ms. On i3 the window is mapped
     off-screen or unmapped and the switcher grabs the keyboard
     (`XGrabKeyboard`) instead.
  3. The window never gets the keyboard. sway gives no focus to a window
     that a fullscreen window hides, so after Alt+Tab over a fullscreen
     window the release goes to that window. A focus watchdog in the
     daemon (`focusWatchdog`, 500 ms after the map's first frame is presented;
     a map the window never took is left to the wedge watchdog) commits the
     selection when no focus-in came, as if Alt were already up: the user
     asked to switch, and focusing a window leaves the fullscreen one on
     sway and i3. It is not armed while the i3 grab reads the keys. In
     the window, a Tab or key-above-Tab press with Alt up also stands for
     the missed release and commits, as the i3 grab does.
- **Keyboard focus while shown** is the switcher's: Tab, arrows, W, Q, Esc
  reach it as keys. The compositor's own Alt+Tab binding still fires on
  each Tab on sway, i3 and niri (bindings beat clients): `Next` while shown
  advances exactly as a Tab key would, and the window ignores a Tab key
  event that the bus already counted (the builder picks the dedupe, e.g. by
  only the bus advancing on Tab).

## Desktop wiring

| Desktop | Alt+Tab, Alt+Shift+Tab, Alt+` | Window | Replaces |
|---|---|---|---|
| sway | `bindsym Mod1+Tab exec sengu switcher next` etc. in the config, with `# help:` lines | rule: floating, no border, app ID `sengu-switcher` | nothing (new) |
| i3 | same with `exec --no-startup-id` | rule: floating, no border, class `sengu-switcher` | nothing (new) |
| niri | `Alt+Tab { spawn "sengu" "switcher" "next"; }` etc. with `// help:` lines; Alt+` as `Alt+grave`, `Alt+backslash`, `Alt+masculine` (see "The ` key") | rule: no focus ring, border or shadow, floating (niri centres it), as the launcher's | the Noctalia `window-switcher` lines, and niri's own `recent-windows` switcher (turned off) |
| COSMIC | the `WindowSwitcher` and `WindowSwitcherPrevious` system actions point at `sengu switcher next` and `previous` (Dockerfile `sed` with a `grep` guard that fails the build when upstream renames them, as the playerctl edit does); Alt+` added in the shortcuts `defaults` (guarded like Super+;) | cosmic-comp patches 0008 (placement: centred on the focused output) and 0009 (not a toplevel: not in the dock, the panel title, the overview or its own list) extended to the app ID `sengu-switcher` | cosmic-launcher's alt-tab (cosmic-launcher stays installed) |

Two builds as the launcher: Wayland (`-tags sengugio,nox11,novulkan`,
patched Gio) for sway, COSMIC and niri; X11 (`-tags novulkan`, stock Gio)
for i3. A Dockerfile stage `switcher-build` beside `launcher-build`, and
the COSMIC helper in `sengu-applets` if that route is taken (check
`tools/stage-key.py`: a new applet must not move the COSMIC prebuilt keys
of other stages). Not on agent: Dockerfile.agent removes the binary, the
autostart, the bindings and the helper, and `check-switcher.sh` proves it.

## Also changes

- `tools/gen-shortcuts.py` output (`shortcuts.txt` per variant) and
  `tools/shortcuts-cosmic.txt`; Sengu Welcome's Shortcuts page if it lists
  window keys.
- `site/guide/`: a "Switch between apps and windows" section (Alt+Tab,
  Alt+`, W, Q, previews and why some show an icon) on the page about
  windows or the desktop basics.
- AGENTS.md: a "Window switcher on Alt+Tab" row in the feature table, the
  i18n domain `sengu-switcher` in the Translations row.
- `pkg/i18n/po/sengu-switcher/` with `it.po` and `es.po`.

## Tests

- `pkg/switcher`: the model and key state machine (quick tap, Alt released
  before focus, Tab through bus and key not counted twice, W and Q, Esc,
  MRU from focus events, exclusions), each backend's parsing against
  recorded fixtures (sway and i3 `get_tree` and events, niri JSON, the
  COSMIC helper's JSON lines).
- `cmd/sengu-switcher`: goldens `testdata/switcher-*.png` for: previews,
  icon cards, mixed, window row active, many apps, day palette, i3 opaque,
  Italian.
- `test/switcher/check-switcher.sh --repo` (CI) and `IMAGE FLAVOR`
  (desktop-images.yml): the stage, the session lines, the bindings and
  window rules per variant, the COSMIC action edits, the agent removal.
- Manual, in a booted VM per desktop (recorded in this note when done): a
  quick tap switches without a flash; a held Alt+Tab shows within 100 ms
  of the 120 ms quick-tap threshold; Alt released mid-animation never
  leaves it stuck; Alt+Tab from a fullscreen window switches to the
  previous app and leaves no panel behind; windows on another
  workspace switch workspace; previews appear for on-screen windows and
  after a visit for the others.

## Left to the builder

- Go Wayland client vs Rust helper for COSMIC, and the capture client's
  language on sway and niri.
- The exact tile and card sizes on small screens, the animation (if any) of
  the selection ring.
- How Tab is deduplicated between the bus and the key.
- Whether niri's IPC gives enough geometry for cropping: yes, from the
  niri-ipc v26.04 types (read from source; Task 10 confirms on a live niri).
  `Window.layout` has `tile_size` (w, h, logical, fractional) and
  `tile_pos_in_workspace_view` (x, y, `Option`, none for windows off screen),
  plus `window_size` and `window_offset_in_tile`. The niri backend sets
  `Window.Rect` from the tile (position and size, rounded); the position is
  within the workspace view, which equals output-logical pixels for the
  active workspace. Windows with no position get an empty Rect. Stock 26.04 fills the position only for floating windows (`tiles_with_ipc_layouts` in `src/layout/scrolling.rs` leaves it null), so `patches/niri/0002-sengu-tile-pos-in-workspace-view.patch` backports upstream's fix (b6fc9d9c59, c858d6a9bf, e7a92816d8) until the next niri bump.
