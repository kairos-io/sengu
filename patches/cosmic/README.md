# COSMIC patches

Sengu's changes to the COSMIC components that `tools/cosmic-build.sh` builds
from source. The Dockerfile copies this directory to `/usr/share/sengu-patches`
(override with `COSMIC_PATCHES`).

Layout:

- `<repo>/*.patch` is applied with `patch -p1` in the unpacked source of that
  repo (`cosmic-comp`, `cosmic-panel`, ...), in name order. For a directory
  passed to `cosmic-build.sh` (the `applets/` workspace), `<repo>` is the
  directory's base name.
- `libcosmic/*.patch` is applied, in name order, to every libcosmic git checkout
  that the repo's `Cargo.lock` names (`git+https://github.com/pop-os/libcosmic`).
  Each checkout gets a stamp `.sengu-patched-<sha256 of these patches>` and is
  patched once; components built later in the same stage see it already patched.

Current patches: `libcosmic/0001-window-controls-left.patch` (window buttons
on the left), `cosmic-settings-daemon/0001-window-controls-left-gtk.patch`
(GTK's `button-layout` follows that key, so Flatpak and GTK apps match) and
`cosmic-greeter/0001-sengu-centred-login.patch` (the login screen) and
`cosmic-greeter/0002-sengu-lock-screen.patch` (the lock screen in the same
look; it applies after 0001) and
`cosmic-comp/0001-sengu-effects-config.patch` (cosmic-comp reads and
watches Sengu's window effect settings, the cosmic-config context
`io.kairos.Sengu.Effects`; the first patch of the effects series, see
`docs/superpowers/specs/2026-11-30-cosmic-effects-design.md`) and
`cosmic-comp/0002-sengu-effect-framework.patch` (the window effect
framework: a window with a running effect is drawn from an offscreen
texture through one effect shader; and the first effect, a new window that
grows from its dock icon or fades in; it applies after 0001) and
`cosmic-comp/0003-sengu-close-effects.patch` (a closing window is captured
to a texture before its surface goes and shrinks and fades, fades, or burns
away from the bottom up; it applies after 0002) and
`cosmic-comp/0004-sengu-genie.patch` (a minimized window pours into its
dock icon through a funnel and pours back out when it is restored; it
applies after 0003) and
`cosmic-comp/0005-sengu-spring-maximize.patch` (a window maximizes,
restores and snaps to an edge with a spring that overshoots slightly,
instead of COSMIC's tween; it applies after 0004) and
`cosmic-comp/0006-sengu-wobbly.patch` (a window moved by the pointer
bends like jelly on a 4x4 spring grid and settles when it is let go; it
applies after 0005) and
`cosmic-comp/0007-sengu-launch-cursor.patch` (with `launch_cursor` on,
the pointer shows the cursor theme's `progress` shape from the moment the
dock, the app library or the launcher asks for an activation token to start
an app until the app uses it, any window maps, or 10 s; it replaces every
cursor but a move or resize grab's; it applies after 0006) and
`cosmic-comp/0008-sengu-launcher-placement.patch` (Sengu's two Gio panels,
which cannot place themselves, open in a fixed place every time, outside
the cascade of new windows, and are put back there when they set their
window geometry after mapping: the Super+Esc launcher, app id
`sengu-launcher`, centred near the top of the output, and the Alt+Tab
window switcher, app id `sengu-switcher`, in the middle of it; it applies
after 0007) and
`cosmic-comp/0009-sengu-launcher-not-a-toplevel.patch` (the launcher and
the switcher are left out of the toplevel lists, so the dock, the panel's
window title, the workspaces overview and the switcher itself do not show
them; it applies after 0008) and
`cosmic-comp/0010-sengu-software-renderer-shaders.patch` (a backport of
upstream aef7e8ba: the llvmpipe renderer used when there is no GPU render
node compiles cosmic-comp's shaders too, so capturing a window with a
frosted background no longer crashes the compositor; drop it on the COSMIC
bump that contains that commit; it applies after 0009) and
`cosmic-comp/0011-sengu-unmap-toplevel.patch` (a window whose client
unmaps it leaves the layout, and its next map is a new window's, on top and
focused; this holds for every Wayland window, which loses its place, tile and
workspace as xdg-shell says for an unmap: the launcher and the switcher hide and show that way, and without
this they opened behind the other windows from the second time on; the two
panels also get no open effect; it applies after 0010) and
`cosmic-applets/0001-sengu-dock-magnify.patch` (with `magnify` on in
`io.kairos.Sengu.Effects`, the dock's icons grow under the pointer, the
neighbours less, like macOS; each icon keeps its slot and grows away from
the screen edge into a strip one icon thick, and the app list's desktop
entry asks for that strip with `X-SenguOverflow=true`) and
`cosmic-applets/0002-sengu-launch-bounce.patch` (with `launch_bounce` on,
the dock icon of an app the dock starts hops into the same strip until a
window for it appears, or any window when only it bounces, or 10 s; the
strip is now there when `magnify` or `launch_bounce` is on; it applies
after 0001) and
`cosmic-panel/0001-sengu-applet-overflow.patch` (the panel gives such an
applet the strip's thickness in `SENGU_OVERFLOW_SIZE`, from the panel size
it passes as `COSMIC_PANEL_SIZE`; when the applet's window has the strip, the
panel makes its layer surface one icon thicker on the side away from the
edge, transparent and without input, and drops it while autohidden; the
bar, its blur and the exclusive zone stay as they were, so windows do not
move). The panel does not read `magnify`: it follows the window's real
size, so a toggle cannot leave the two out of step. The two patches go
together: without the cosmic-panel patch the strip makes the dock thicker.

The cosmic-comp, cosmic-applets and cosmic-panel patches are made as commits with `git format-patch -1
--no-signature`, so their header is the commit message (the `From`,
`Subject` and `---` lines before the diff are ignored by `patch -p1`).

Only what `cosmic-build.sh` builds is patched: greetd and pop-launcher are built
by their own Dockerfile stages, so patches for them are not applied.

A patch that does not apply fails the build. `CARGO_TARGET_DIR` gets a
`/<first 12 hex of the sha256 of all patches>` suffix when there are patches, so
a cached target dir cannot hold code built without them.

Header rule (see `patches/i3lock-indicator.patch`): start every patch with a
comment block that says what it changes, why, and which upstream version it was
made against, then the unified diff with `a/` and `b/` prefixes (`-p1`).

## libcosmic revisions at epoch-1.11.0

The `Cargo.lock` of each repo `cosmic-build.sh` builds (the Dockerfile
`cosmic-shell` and `cosmic-apps` stages), at tag `epoch-1.11.0`:

| libcosmic rev | Repos |
|---|---|
| `430f3d48a97d` | cosmic-settings-daemon, cosmic-panel, cosmic-applets, cosmic-bg, cosmic-osd, cosmic-notifications, cosmic-launcher, cosmic-app-library, cosmic-idle, xdg-desktop-portal-cosmic, cosmic-settings, cosmic-files, cosmic-term, cosmic-edit, cosmic-store, cosmic-greeter |
| `d922ac380134` | cosmic-comp |
| `8cb10bf6e24b` | cosmic-workspaces-epoch |
| none | cosmic-session, cosmic-randr, cosmic-screenshot |

`src/config/mod.rs` and `src/widget/header_bar.rs`, the files
`libcosmic/0001-window-controls-left.patch` changes, are the same at the three
revisions, so one patch serves them all. When an epoch bump makes a patch fail
on one revision, the build stops at that component: list the revisions again
(`gh api` the `Cargo.lock` of each repo at the new tag) and refresh the patch.
`applets/` (Sengu's own applets) must pin one of the revisions above.
