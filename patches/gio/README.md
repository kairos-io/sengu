# Gio patches

Sengu's changes to Gio (`gioui.org`), for the Wayland builds of
`cmd/sengu-launcher` and `cmd/sengu-switcher` only. They are made against
**gioui.org v0.10.3**, the version `go.mod` pins.

The repository's `go.mod` stays on stock Gio. The Dockerfile's `gio-patched`
stage copies `$(go env GOMODCACHE)/gioui.org@v0.10.3` to `/gio`, applies each
patch in name order with `patch -d /gio -p1` and runs the patches' own tests
(`go test -modfile=<a copy of go.mod with the replace> gioui.org/app`). A
program's stage takes `COPY --from=gio-patched /gio /gio`, runs
`go mod edit -replace gioui.org=/gio` inside that stage only and builds with
`-tags sengugio,nox11,novulkan`. Everything else (Sengu System, Welcome, the
installer, CI, the launcher's and the switcher's tests and their X11 builds
for i3) uses stock Gio; they build there through `surface_stock.go`.

To run the patches' tests by hand: apply them to a copy as above, then
`go test -modfile=/tmp/gio.mod -tags nox11,novulkan gioui.org/app` with
`/tmp/gio.mod` a copy of `go.mod` given the replace (cgo, xkbcommon, EGL
and Wayland headers).

- `0001-sengu-transparent-window.patch`: `app.Transparent()` and
  `(*app.Window).SetInputRegion` on Wayland (an alpha EGL config, a
  transparent clear, an empty opaque region, and a `wl_surface` input
  region), so the launcher's panel floats over the desktop and a click
  beside it reaches the window below. The input region is also the
  `xdg_surface` window geometry, so the compositor places, centres and
  frames the panel, not the transparent surface around it (no focus ring
  or shadow around the clear area); the configured size and the size
  limits then refer to that geometry.

- `0002-sengu-unmap-and-map-again.patch`: `(*app.Window).SetVisible` and
  `CanSetVisible` on Wayland. Hiding attaches a NULL buffer (the xdg-shell
  unmap); showing sends the toplevel's app ID, title, size limits and window
  geometry again and makes the initial commit, so the compositor maps the
  same surface after one configure. The launcher keeps one window for the
  session and maps it on each Show: a new window (connection, EGL context,
  first frame) took long enough that the first keys after Super+Esc went to
  the window that had the focus. The launcher also makes that window when
  the daemon starts and hides it before its first map; the patch then acks
  that first configure only on the first Show, and draws one frame while
  hidden, so the first Show is as fast as the later ones. A configure that
  arrives while hidden after the done of a wl_display.sync sent with the
  unmap is the compositor's initial configure for the unmapped surface:
  cosmic-comp sends it at once and no other after the map's initial
  commit, so the next Show acks it and draws. One that arrives before the
  done may predate the unmap (sway) and is dropped.

- `0003-sengu-swap-interval-when-current.patch`: turns off EGL's swap
  interval once the context is current. Upstream Gio calls
  `eglSwapInterval(0)` before any `eglMakeCurrent`, where it changes
  nothing, so Mesa keeps interval 1 and each `eglSwapBuffers` waits for a
  frame callback of Mesa's own. The one pending when the window unmaps
  never fires, and the first swap after the next map blocked forever on
  COSMIC. An upstream Gio bug, worth reporting.

- `0004-sengu-modifiers-on-enter.patch`: on a keyboard enter, the
  `wl_keyboard.modifiers` event that follows it is compared with Alt: when
  Alt is up, the window gets an Alt release `key.Event`. Alt+Tab is the
  compositor's binding, so the switcher's window gets the keyboard while
  Alt is held, a few milliseconds later; a release in between went to the
  window that had the keyboard, and the switcher's panel stayed open. The
  same patch names the key above Tab (xkb keycode 49, evdev `KEY_GRAVE`)
  `` ` `` on every layout (`\` on Italian, `º` on Spanish, a dead key), so
  the switcher's Alt+` matches it by hardware code; the text the key types
  does not change. Tests: `app/os_wayland_sengu_keys_test.go`
  (`TestModifiersOnEnterSynthesizesAltRelease`,
  `TestKeyAboveTabIsGraveOnEveryLayout`). The X11 build (i3) has neither:
  the switcher's daemon grabs the keyboard there and reads keycodes itself
  (`cmd/sengu-switcher/grab.go`).

Re-check on every Gio bump; Renovate PRs for gioui.org must rebuild the
`gio-patched` stage.
