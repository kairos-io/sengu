# Sengu Switcher Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Alt+Tab shows a resident Sengu switcher (big app icons on top, the selected app's windows as previews below) on sway, i3, niri and COSMIC.

**Architecture:** A pure-Go model and backends in `pkg/switcher` (window list, MRU, selection and key state machine, capture), a Gio daemon `cmd/sengu-switcher` built like `cmd/sengu-launcher` (persistent prewarmed window, bus name `io.kairos.SenguSwitcher1`), `sengu switcher ...` in `cmd/sengu` for the key bindings, and a small Rust helper in `applets/` for COSMIC's Wayland protocols.

**Tech Stack:** Go 1.x, Gio v0.10.3 (+ Sengu patches), godbus/dbus v5, i3 IPC, niri IPC JSON, wlr-screencopy, Xlib (i3), Rust + cosmic-client-toolkit (COSMIC helper).

**Spec:** `docs/superpowers/specs/2026-12-09-sengu-switcher-design.md` (read it first; mock-ups board D at https://claude.ai/artifact/AtmDrzQqLp9r81KEe3ZhUJ).

## Global Constraints

- Same window, keys and order on sway, i3, niri, COSMIC (AGENTS.md "Every desktop variant has the same feature set").
- Quick tap: Alt released < **120 ms** after the first Alt+Tab focuses the previous app and never maps a visible panel.
- Held Alt+Tab: panel on screen within **100 ms**; the panel never waits for a picture.
- Opens with MRU index **1** selected (Alt+Tab) or the last app (Alt+Shift+Tab).
- Excluded windows: app IDs `sengu-switcher`, `sengu-launcher`. Sengu Welcome and Sengu System are listed.
- Window pictures in memory only, never on disk; dropped when the window closes.
- Tiles **84 px**, shrinking toward **56 px** with many apps, then the row scrolls; window dots up to **3**.
- Snapshot debounce: at most once a second on focus or workspace change (sway, niri, i3).
- The ` key is the key above Tab: keycode **49** on sway and i3 (`bindcode`); matched by hardware code inside the panel.
- Scratchpad windows (sway, i3) are listed; focusing one runs `[con_id=N] scratchpad show`.
- Bus name and path `io.kairos.SenguSwitcher1`, `/io/kairos/SenguSwitcher1`; methods `Next`, `Previous`, `AppWindows`, `Hide`.
- i18n domain `sengu-switcher`, Italian and Spanish; run `go run ./tools/i18n update` after marking strings.
- Not on agent; not on the server.
- Push straight to `main` (repo owner's rule), each task green on its own; watch main CI after each push.
- COSMIC prebuilt keys must not move for existing stages: check `python3 tools/stage-key.py` before and after any Dockerfile change.

## Review Focus

1. **Alt released before the window has keyboard focus** (fast typist, slow compositor): the switcher must commit, not stay open. Test: Task 1 `TestAltReleasedBeforeFocusCommits`; manual check in Task 10.
2. **Tab counted twice** (compositor binding fires `Next` on the bus and the focused window also sees Tab): one press, one step. Test: Task 1 `TestTabFromBusAndKeyCountsOnce`.
3. **A window closes while the panel is open** (W, Q, or the app exits itself): the selection moves to a neighbour, the app tile goes when its last window does, the panel never shows a dead card. Test: Task 1 `TestWindowClosedWhileOpen`.
4. **Only one app, or none** (fresh login, everything closed): Alt+Tab with one app cycles its windows; with no windows it does nothing and maps nothing. Test: Task 1 `TestSingleAppAndEmpty`.
5. **The persistent window wedges after a hide** (the launcher's open bug: the window thread stuck in `eglSwapBuffers` after Show, Esc, Show on COSMIC): the switcher reuses the same Gio patch, so it inherits it. Task 0 fixes it in the shared code first; Task 5 adds a watchdog test `TestShowNotHandledRestartsWindow`.

---

### Task 0: Fix the persistent-window hang the launcher has on COSMIC

The launcher on COSMIC v0.3.5 shows once, and after Esc the next Show never appears: the Gio window goroutine is blocked in `eglSwapBuffers` (`gioui.org/internal/egl.(*Context).Present` from `(*Window).processFrame`), and later Show messages queue on `gioWindow.post`. The switcher uses the same mechanism (`patches/gio/0002-sengu-unmap-and-map-again.patch`), so this comes first. Diagnosis is in progress on the live host (WAYLAND_DEBUG log of Show, Esc, Show); this task takes that evidence.

**Files:**
- Modify: `patches/gio/0002-sengu-unmap-and-map-again.patch` (and/or a new `patches/gio/0003-...`), `patches/gio/README.md`
- Modify: `cmd/sengu-launcher/main.go` (window loop `(*gioWindow).run`, `post`)
- Test: `cmd/sengu-launcher/bus_test.go`

**Interfaces:**
- Produces: a hide/show cycle that never blocks the window goroutine; `(*gioWindow).post` never blocks the daemon goroutine (bounded or dropped when the window is wedged).

- [ ] **Step 1:** From the WAYLAND_DEBUG log, name the request Mesa waits on (a `wl_buffer.release` that never comes after the NULL attach, or a frame callback). Write the finding into the patch header's "Why".
- [ ] **Step 2: Write the failing test** `TestShowAfterWedgedWindowRestartsIt` in `cmd/sengu-launcher/bus_test.go`: a fake `window` whose show never returns; `daemon.run` must call `host.open` again within `windowWedgeTimeout` (1 s) and the second Show must reach the new window.
- [ ] **Step 3:** Run `go test -tags nox11,novulkan -run TestShowAfterWedged ./cmd/sengu-launcher/`; expect FAIL.
- [ ] **Step 4:** Fix the cause in the Gio patch (e.g. destroy and recreate the `wl_egl_window`/EGL surface on map so Mesa starts with free buffers, or wait for the buffer release before the NULL attach), and add the watchdog in the daemon: a Show not acknowledged by the window within `windowWedgeTimeout` marks it dead (`markDead`) and opens a new one.
- [ ] **Step 5:** Run the launcher tests: `go test -race -tags nox11,novulkan ./cmd/sengu-launcher/...`; PASS.
- [ ] **Step 6:** Build the patched Wayland binary (`docker buildx build --target launcher-build`), copy it to the live host, reproduce Show, Esc, Show ten times: it shows every time.
- [ ] **Step 7:** Commit `fix(launcher): show again after Esc on COSMIC` and push to main.

### Task 1: The model and key state machine (`pkg/switcher`)

**Files:**
- Create: `pkg/switcher/model.go`, `pkg/switcher/keys.go`, `pkg/switcher/model_test.go`, `pkg/switcher/keys_test.go`

**Interfaces:**
- Produces:
  - `type Window struct { ID string; AppID string; Title string; Workspace string; Output string; Focused, Minimized, Scratchpad bool; Rect image.Rectangle }`
  - `type App struct { ID string; Windows []Window }` (windows most recent first)
  - `type Model struct` with `func NewModel(exclude []string) *Model`, `func (m *Model) SetWindows(ws []Window)`, `func (m *Model) Focused(id string, at time.Time)` (MRU update), `func (m *Model) Apps() []App` (MRU order, focused app first)
  - `type Selection struct { App int; Window int; InWindows bool }`
  - `type Action struct { Kind ActionKind; WindowID string; AppID string }`, `ActionKind`: `ActNone, ActMap, ActFocus, ActClose, ActQuit, ActCancel`
  - `type Session struct` with `func (m *Model) Begin(kind BeginKind, now time.Time) *Session` (`BeginNext`, `BeginPrevious`, `BeginAppWindows`), `func (s *Session) Bus(kind BeginKind, now time.Time) []Action`, `func (s *Session) Key(k Key, now time.Time) []Action`, `func (s *Session) Tick(now time.Time) []Action` (emits `ActMap` at 120 ms), `func (s *Session) FocusIn(altDown bool, now time.Time) []Action`, `func (s *Session) Selection() Selection`
  - `type Key struct { Code KeyCode; Release bool }`, `KeyCode`: `KeyTab, KeyShiftTab, KeyLeft, KeyRight, KeyUp, KeyDown, KeyAboveTab, KeyW, KeyQ, KeyEsc, KeyAlt`
  - `const QuickTap = 120 * time.Millisecond`

- [ ] **Step 1: Write the failing tests** in `model_test.go`: `TestAppsGroupedByAppIDInMRUOrder` (focus events A1, B1, A2 → apps [A, B], A's windows [A2, A1]), `TestExcludedAppIDs` (`sengu-switcher`, `sengu-launcher` never listed), `TestNeverFocusedWindowsFollowInDesktopOrder`, `TestScratchpadWindowsListed`.
- [ ] **Step 2:** Write the failing tests in `keys_test.go`: `TestQuickTapFocusesPreviousWithoutMap` (Begin at t, Alt release at t+80ms → `[ActFocus{app 1's first window}]`, no `ActMap`), `TestHeldMapsAt120ms` (Tick at t+120ms → `ActMap`), `TestShiftTabStartsOnLastApp`, `TestDownEntersWindowsAndAboveTabCycles`, `TestUpLeavesWindows`, `TestAltReleasedBeforeFocusCommits` (`FocusIn(altDown=false)` → `ActFocus`), `TestTabFromBusAndKeyCountsOnce` (bus `Next` then a Tab key at the same press → one step), `TestWClosesOnlyAWindow` (W on app row → no action; in windows → `ActClose`), `TestQQuitsApp`, `TestEscCancels`, `TestWindowClosedWhileOpen` (SetWindows without the selected window → selection on its neighbour; last window gone → tile gone), `TestSingleAppAndEmpty` (no windows → Begin returns a session whose Tick never maps and Alt release does nothing; one app with 2 windows → Alt+Tab selects its second window), `TestAppWindowsBeginsOnSecondWindow`.
- [ ] **Step 3:** Run `go test ./pkg/switcher/`; expect FAIL (undefined).
- [ ] **Step 4:** Implement `model.go` and `keys.go`. Tab dedupe: while a session is open, the bus `Next`/`Previous` advances and a Tab key event is ignored when a bus advance arrived within 50 ms before it (and the reverse), so either path alone works.
- [ ] **Step 5:** Run `go test -race ./pkg/switcher/`; PASS. Add `./pkg/switcher/...` to the `go vet`/`go test` lines of `.github/workflows/ci.yml` (line ~134).
- [ ] **Step 6:** Commit `feat(switcher): window model and key state machine` and push.

### Task 2: sway and i3 backend

**Files:**
- Create: `pkg/switcher/backend.go`, `pkg/switcher/i3ipc.go`, `pkg/switcher/i3ipc_test.go`, `pkg/switcher/testdata/sway-tree.json`, `i3-tree.json`, `sway-events.jsonl`

**Interfaces:**
- Produces:
  - `type Backend interface { Windows(ctx) ([]Window, error); Events(ctx) (<-chan Event, error); Focus(ctx, w Window) error; Close(ctx, id string) error; Capture(ctx, ids []string, maxW int) <-chan Picture }`
  - `type Event struct { Kind EventKind; Window Window }` (`EvFocus, EvNew, EvClose, EvTitle, EvWorkspace`)
  - `type Picture struct { WindowID string; Img image.Image; At time.Time }`
  - `func NewI3IPC(socket string) Backend` (socket from `SWAYSOCK` or `I3SOCK`)
  - `func Detect(getenv func(string) string) (Backend, error)` (picks sway/i3, niri, or COSMIC helper)
- [ ] **Step 1: Write the failing tests:** `TestI3TreeToWindows` (recorded `get_tree` → windows with app_id/class, title, workspace name, output, rect, scratchpad flag for `__i3_scratch`), `TestI3EventsToEvents` (recorded `window` events: focus, new, close, title), `TestI3FocusCommand` (`Focus` sends `[con_id=N] focus`, or `[con_id=N] scratchpad show` for a scratchpad window, over a fake socket), `TestI3CloseCommand` (`[con_id=N] kill`).
- [ ] **Step 2:** Record the fixtures on a sway and an i3 session (`swaymsg -t get_tree -r`, `swaymsg -t subscribe -m '["window","workspace"]'`), at least one floating, one tiled, one scratchpad and one Xwayland window.
- [ ] **Step 3:** Run; FAIL. Implement the i3 IPC framing (`i3-ipc` magic, type, length) in pure Go. Run; PASS.
- [ ] **Step 4:** Commit `feat(switcher): sway and i3 windows` and push.

### Task 3: niri backend

**Files:**
- Create: `pkg/switcher/niri.go`, `pkg/switcher/niri_test.go`, `pkg/switcher/testdata/niri-windows.json`, `niri-events.jsonl`

**Interfaces:**
- Produces: `func NewNiri(socket string) Backend` (socket `NIRI_SOCKET`).

- [ ] **Step 1:** Record `niri msg --json windows`, `niri msg --json workspaces` and `niri msg --json event-stream` on niri 26.04; note whether a window carries tile geometry (position and size on its output). Write the answer into the spec's "Left to the builder" line on niri.
- [ ] **Step 2: Write the failing tests:** `TestNiriWindows` (id, app_id, title, workspace name or index, output, focused; Rect when niri gives it, empty otherwise), `TestNiriEvents` (WindowOpenedOrChanged, WindowClosed, WindowFocusChanged → Events), `TestNiriFocusAndClose` (`{"Action":{"FocusWindow":{"id":N}}}`, `CloseWindow`).
- [ ] **Step 3:** Run; FAIL. Implement. Run; PASS.
- [ ] **Step 4:** Commit `feat(switcher): niri windows` and push.

### Task 4: `sengu switcher` and the bus contract

**Files:**
- Modify: `cmd/sengu/launcher.go` → extract the call, start and wait helpers into `cmd/sengu/resident.go` (`type resident struct { name string; path dbus.ObjectPath; iface string; binary string }`, `func (r resident) call(conn, method string) error`, `start`, `wait`), used by both
- Create: `cmd/sengu/switcher.go`, `cmd/sengu/switcher_test.go`
- Modify: `cmd/sengu/main.go` (subcommand list, help)

**Interfaces:**
- Consumes: none.
- Produces: `sengu switcher [next|previous|app-windows|hide]`: calls `Next`, `Previous`, `AppWindows`, `Hide` on `io.kairos.SenguSwitcher1` with `FlagNoAutoStart` and `launcherCallTimeout` (2 s); when unowned (not for `hide`) starts `sengu-switcher --daemon` detached and retries; exit 3 without a session bus or graphical session, 127 without the binary, 1 on other failures.

- [ ] **Step 1: Write the failing tests** `TestSwitcherCallsMethod` (each argument → its method on a private `dbus-daemon`, as the launcher tests do), `TestSwitcherStartsDaemon`, `TestSwitcherHideDoesNotStart`, `TestSwitcherNoSession` (exit 3), and keep every existing `TestLauncher*` green.
- [ ] **Step 2:** Run `go test ./cmd/sengu/ -run 'Switcher|Launcher'`; FAIL.
- [ ] **Step 3:** Extract `resident`, implement `cmdSwitcher(args []string, stderr io.Writer) int`. Run; PASS.
- [ ] **Step 4:** Commit `feat(sengu): switcher subcommand` and push.

### Task 5: The daemon and its window (`cmd/sengu-switcher`)

**Files:**
- Create: `cmd/sengu-switcher/main.go` (`--daemon`, `app.ID = "sengu-switcher"`), `bus.go` (`io.kairos.SenguSwitcher1`), `ui.go` (layout of board D), `keys.go` (Gio key events → `switcher.Key`, matching the key above Tab by hardware code), `surface_sengugio.go`, `surface_stock.go` (copy the launcher's, same build tags), `thumbs.go` (picture store), `ui_test.go`, `bus_test.go`, `screenshot_test.go`, `testdata/switcher-*.png`
- Modify: `pkg/launcher/icons.go` only if an exported helper is missing for loading an app's icon by app ID (desktop entry `StartupWMClass` / `Icon` lookup); otherwise reuse `launcher.NewIcons` and the desktop scan.
- Create: `pkg/i18n/po/sengu-switcher/{sengu-switcher.pot,it.po,es.po}`; add the domain to `tools/i18n`.

**Interfaces:**
- Consumes: Task 1 `Model`, `Session`, `Key`, `Action`; Task 2/3 `Backend`, `Detect`, `Picture`.
- Produces: the binary; `type UI struct` with `func (u *UI) Layout(gtx layout.Context, apps []switcher.App, sel switcher.Selection, pics map[string]image.Image) layout.Dimensions`; `const windowWedgeTimeout = time.Second` (as Task 0).

- [ ] **Step 1: Write the failing UI tests and goldens** (`go test -tags nox11,novulkan -run TestSwitcherScreenshots ./cmd/sengu-switcher/ -update` rewrites them): `switcher-previews.png` (7 apps, Firefox selected, 3 cards with pictures), `switcher-icon-cards.png` (no pictures), `switcher-mixed.png`, `switcher-window-row.png` (selection on a card), `switcher-many-apps.png` (20 apps: tiles at 56 px and the row scrolled to the selection), `switcher-day.png`, `switcher-opaque.png` (stock build look), `i18n-it-switcher.png`. Values from the mock: tile 84 px icon in a 108 px cell, gap 12, panel padding 22, radius 30, card 208×132, card gap 14; selection ring 1.5 px in the theme accent at 0.6 alpha over a 0.14 text-tint fill; dots 5 px in `subtext`.
- [ ] **Step 2:** Write the failing daemon tests: `TestBusNextBeginsSession`, `TestQuickTapNeverMapsVisible` (fake window records map calls with opacity; Alt release at 80 ms → no visible frame, focus called on the backend), `TestFocusInWithAltUpCommits`, `TestCaptureLandsAfterMap` (picture arrives after `ActMap` → next frame uses it), `TestShowNotHandledRestartsWindow` (Task 0's watchdog, reused), `TestHoverSelectsClickFocuses` (pointer over a tile or card moves the selection; a click emits `ActFocus` at once), `TestPanelOnFocusedOutput` (two outputs, focused window on the second → the panel maps there).
- [ ] **Step 3:** Run; FAIL. Implement: the daemon owns the backend, the model and one prewarmed hidden window; `Next` on the bus starts a session, maps the window at once with an empty (fully transparent, no input region) frame so it gets keyboard focus and the Alt release, and draws the panel when `Session.Tick` returns `ActMap`. Pictures: show the stored snapshot or the icon, ask `Backend.Capture` for the listed windows in the background and redraw as each lands.
- [ ] **Step 4:** Run `go vet -tags nox11,novulkan ./cmd/sengu-switcher/... && go test -race -tags nox11,novulkan ./cmd/sengu-switcher/...`; PASS. Add both to the CI "launcher tests" job (or a new "switcher tests" job beside it, `.github/workflows/ci.yml:204`).
- [ ] **Step 5:** `go run ./tools/i18n update`, translate the new strings in `it.po` and `es.po` (hint line: "app", "windows", "window", "close", "quit app", "N windows", "Workspace N"), `go run ./tools/i18n check`; PASS.
- [ ] **Step 6:** Commit `feat(switcher): the switcher window` and push.

### Task 6: Alt state on focus (Gio patch 0003) and the i3 grab

**Files:**
- Create: `patches/gio/0003-sengu-modifiers-on-enter.patch`; modify `patches/gio/README.md`, the Dockerfile stage that applies Gio patches (in `launcher-build`, so `switcher-build` can share it)
- Create: `cmd/sengu-switcher/x11grab.go` (`//go:build !nox11`: `XQueryKeymap` for Alt, `XGrabKeyboard` on the root while a session is open, `XUngrabKeyboard` at the end), `x11grab_stub.go`

**Interfaces:**
- Produces: in the patched Gio, a `key.Event` with `Name: key.NameAlt` and `State: key.Release` delivered on keyboard enter when `wl_keyboard.modifiers` shows Alt up at enter time and Alt was down at the last `Next`; on i3, the daemon's own X11 check calls `Session.FocusIn(altDown, now)`.

- [ ] **Step 1: Write the failing test** `TestModifiersOnEnterSynthesizesAltRelease` against the patched module copy (same harness the launcher's patched build uses).
- [ ] **Step 2:** Implement the patch (store the `depressed` mask from `wl_keyboard.modifiers`; after `keyboard enter`, compare with the Alt mask) and the i3 grab. Run; PASS.
- [ ] **Step 3:** Commit `feat(switcher): know Alt was released before focus` and push.

### Task 7: Capture on sway, niri and i3

**Files:**
- Create: `pkg/switcher/capture_wlr.go` (wlr-screencopy client: shm buffer of the output, crop to `Window.Rect`, scale to `maxW`), `pkg/switcher/capture_x11.go` (`//go:build !nox11`: `XGetImage`/XShm of the root, crop), `pkg/switcher/snapshots.go` (debounced capture on `EvFocus`/`EvWorkspace`, at most once per second; store keyed by window ID; delete on `EvClose`), tests `snapshots_test.go`, `capture_test.go`

**Interfaces:**
- Consumes: Task 2/3 `Backend`, `Event`, `Window.Rect`.
- Produces: `Capture` implemented for sway, niri (when Task 3 found geometry; otherwise it returns no pictures and the spec says niri shows icon cards) and i3; `func NewSnapshots(capture func(ctx, []string) <-chan Picture, debounce time.Duration) *Snapshots` with `Get(id string) (image.Image, bool)`.

- [ ] **Step 1: Write the failing tests:** `TestSnapshotsDebounceOneSecond` (10 focus events in 300 ms → 1 capture), `TestSnapshotsDroppedOnClose`, `TestCropAndScale` (a 3840×2160 synthetic output, window rect at 2× scale → a 416 px wide picture of exactly that region), `TestNothingWrittenToDisk` (capture run with `HOME` and `XDG_*` in a temp dir: the dir stays empty).
- [ ] **Step 2:** Run; FAIL. Implement. Run; PASS.
- [ ] **Step 3:** Commit `feat(switcher): window pictures on sway, niri and i3` and push.

### Task 8: COSMIC helper and backend

**Files:**
- Create: `applets/sengu-switcher-cosmic/` (Cargo member of `applets/`, GPL-3.0-only like the rest of `applets/`): `src/main.rs` (cctk: `ext-foreign-toplevel-list-v1`, `zcosmic_toplevel_info_v1`, `zcosmic_toplevel_manager_v1`, `ext-image-copy-capture-v1` with toplevel sources), JSON lines protocol
- Create: `pkg/switcher/cosmic.go`, `pkg/switcher/cosmic_test.go`, `pkg/switcher/testdata/cosmic-helper.jsonl`
- Modify: `applets/Cargo.toml` (members), the Dockerfile `sengu-applets` stage (install the helper to `/usr/libexec/sengu-switcher-cosmic`)

**Interfaces:**
- Produces: helper protocol on stdout, one JSON object per line: `{"ev":"window","id":"...","app_id":"...","title":"...","workspace":"...","output":"...","activated":bool,"minimized":bool}`, `{"ev":"closed","id":"..."}`, `{"ev":"picture","id":"...","w":N,"h":N,"rgba":"<base64>"}`; requests on stdin: `{"req":"focus","id":"..."}`, `{"req":"close","id":"..."}`, `{"req":"capture","ids":["..."],"max_w":N}`. `func NewCosmic(helper string) Backend`.

- [ ] **Step 1: Write the failing Go tests** against a fake helper (a test binary echoing `testdata/cosmic-helper.jsonl`): `TestCosmicWindowsAndEvents`, `TestCosmicFocusRestoresMinimized` (focus request sent; the helper unminimises then activates), `TestCosmicPictures`.
- [ ] **Step 2:** Run; FAIL. Implement `cosmic.go`. Run; PASS.
- [ ] **Step 3:** Implement the helper; `cargo build` in the `applets` workspace through the same `cosmic-build` directory mode as `sengu-applet-mark`. Check `python3 tools/stage-key.py`: only `sengu-applets`' key may change.
- [ ] **Step 4:** Commit `feat(switcher): COSMIC windows and pictures` and push.

### Task 9: Wiring on the four desktops and the image

**Files:**
- Modify: `rootfs/sway/etc/sway/config`, `rootfs/i3/etc/i3/config`, `rootfs/niri/etc/niri/config.kdl` (bindings with `# help:` / `// help:` lines, the daemon start line, the window rule: floating, no border/focus ring, `sengu-switcher`; on niri remove the Noctalia `window-switcher` lines), `rootfs/cosmic/etc/xdg/autostart/sengu-switcher.desktop`
- Modify: `Dockerfile`: `switcher-build` stage beside `launcher-build` (`-tags sengugio,nox11,novulkan` patched Gio for sway, COSMIC, niri; `-tags novulkan` stock for i3; `--nonsense` exits 2 check), `switcher-${DESKTOP}` stages, COPY into each desktop rootfs; COSMIC: `sed` the `WindowSwitcher` and `WindowSwitcherPrevious` system actions to `sengu switcher next` / `sengu switcher previous` with a `grep` guard, add `(modifiers: [Alt], key: "grave"): Spawn("sengu switcher app-windows")` to `defaults` with a count guard (Task 9 Step 1 decides keysym vs keycode on COSMIC and niri)
- Modify: `patches/cosmic/cosmic-comp/0008-sengu-launcher-placement.patch`, `0009-sengu-launcher-not-a-toplevel.patch` (also match app ID `sengu-switcher`), `patches/cosmic/README.md`
- Modify: `Dockerfile.agent` (remove binary, helper, autostart, i3 lines; check none left)
- Create: `test/switcher/check-switcher.sh` (`--repo` and `IMAGE FLAVOR`), wire `--repo` into `.github/workflows/ci.yml` beside `check-launcher.sh` (line ~515) and `IMAGE` into `desktop-images.yml` and `release.yml`

- [ ] **Step 1:** In a niri and a COSMIC session, check whether the binding syntax accepts a keycode for the key above Tab; record the answer in the spec ("The ` key").
- [ ] **Step 2: Write the failing check:** `check-switcher.sh --repo` asserts the bindings on each variant, the daemon start lines, the window rules, no `noctalia msg window-switcher` left in niri, the COSMIC sed guards in the Dockerfile, the agent removals. Run; FAIL.
- [ ] **Step 3:** Make the changes. Run `test/switcher/check-switcher.sh --repo` and `test/launcher/check-launcher.sh --repo`; PASS. `python3 tools/stage-key.py`: COSMIC prebuilt keys unchanged except the patched `cosmic-comp` if 0008/0009 changed (then expected, and the prebuild job rebuilds it once).
- [ ] **Step 4:** `python3 tools/gen-shortcuts.py`, update `tools/shortcuts-cosmic.txt`, Sengu Welcome's Shortcuts page if it lists window keys.
- [ ] **Step 5:** Docs: AGENTS.md feature-table row "Window switcher on Alt+Tab" (what, where, tests, not on agent/server) and the domain in the Translations row; `site/guide/` section "Switch between apps and windows" on the desktop-basics page (Alt+Tab, Alt+`, W, Q, why some cards show an icon), linked from `index.md` if new.
- [ ] **Step 6:** Commit `feat(switcher): Alt+Tab on every desktop` and push; watch Desktop Images on main until green.

### Task 10: Booted check on each desktop

**Files:**
- Modify: `docs/superpowers/specs/2026-12-09-sengu-switcher-design.md` (record results)

- [ ] **Step 1:** Build an ISO per desktop (the detached `docker:cli` recipe), boot each in QEMU (`driving-qemu-vms` skill), open 4 apps with 2 windows on 2 workspaces.
- [ ] **Step 2:** On each desktop: quick tap switches with no flash; held Alt+Tab shows within 100 ms (QMP screendump timing); Alt released during the first 50 ms never leaves the panel open (20 tries); Tab, ↓, `, W, Q, Esc, hover, click; a window on the other workspace switches workspace; previews live on COSMIC, snapshot/icon elsewhere; Show, Esc-equivalent cancel, Show 10× (Task 0's bug stays fixed for the switcher).
- [ ] **Step 3:** Record pass/fail per row in the spec, fix any failure in the owning task's code, commit `docs(switcher): booted checks` and push.
