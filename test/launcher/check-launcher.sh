#!/usr/bin/env bash
# The checks are strings that the image's sh runs, on purpose.
# shellcheck disable=SC2016
# Sengu Launcher wiring: the Docker stages, the session lines that start it
# and the window rules that make it a panel, on every desktop; none of it on
# the agent image.
#
#   test/launcher/check-launcher.sh --repo           the tree
#   test/launcher/check-launcher.sh IMAGE FLAVOR     a built image
#
# FLAVOR is sway, i3, cosmic, niri or agent. sway, cosmic and niri get the
# Wayland build (patched Gio, no libX11); i3 the build with X11.
set -euo pipefail

usage() { echo "usage: $0 --repo | IMAGE FLAVOR" >&2; exit 2; }
fail=0
pass() { echo "PASS: $*"; }
bad()  { echo "FAIL: $*"; fail=1; }

if [ "${1:-}" = --repo ]; then
    cd "$(dirname "$0")/../.."
    check() { # check DESC CMD
        if sh -c "$2" >/dev/null 2>&1; then pass "$1"; else bad "$1"; fi
    }
    stage="awk '/^FROM / { on = (\$NF == \"launcher-build\") } on' Dockerfile"
    check "Dockerfile: launcher-build is built FROM welcome-build" \
        "grep -qx 'FROM welcome-build AS launcher-build' Dockerfile"
    for d in sway cosmic niri i3 server; do
        check "Dockerfile: stage launcher-$d" "grep -qx 'FROM scratch AS launcher-$d' Dockerfile"
    done
    check "Dockerfile: launcher-\${DESKTOP} AS launcher" \
        'grep -qxF "FROM launcher-\${DESKTOP} AS launcher" Dockerfile'
    check "Dockerfile: desktop-default copies the launcher stage" \
        "grep -qx 'COPY --from=launcher / /' Dockerfile"
    for p in pkg/launcher pkg/flatpak cmd/sengu-launcher; do
        check "launcher-build copies $p" "$stage | grep -q '^COPY $p/ $p/\$'"
    done
    # The patched Gio is the gio-patched stage's, shared with the switcher.
    gio="awk '/^FROM / { on = (\$NF == \"gio-patched\") } on' Dockerfile"
    check "Dockerfile: gio-patched is built FROM welcome-build" \
        "grep -qx 'FROM welcome-build AS gio-patched' Dockerfile"
    check "gio-patched copies patches/gio" "$gio | grep -q '^COPY patches/gio/ patches/gio/\$'"
    check "gio-patched runs the patches' tests on the patched copy" \
        "$gio | grep -q 'go test -modfile=/tmp/gio-patched.mod' && $gio | grep -q 'TestModifiersOnEnter'"
    check "launcher-build takes gio-patched's /gio" \
        "$stage | grep -qx 'COPY --from=gio-patched /gio /gio'"
    check "launcher-build: the Wayland build takes sengugio,nox11,novulkan" \
        "$stage | grep -q 'go build -tags sengugio,nox11,novulkan'"
    check "launcher-build: the X11 build never takes sengugio" \
        "$stage | grep -q 'go build -tags novulkan ' && [ \"\$($stage | grep 'go build' | grep -c 'sengugio.*x11/')\" -eq 0 ]"
    check "gio-patched: the Gio patches apply to a copy and fail loudly" \
        "$gio | grep -q 'patch -d /gio -p1' && $gio | grep -q 'does not apply'"
    check "launcher-build: the replace is in its own stage" \
        "$stage | grep -q 'go mod edit -replace gioui.org=/gio'"
    check "gio-patched: the Gio version comes from go.mod" \
        "$gio | grep -q 'go list -m -f .{{.Version}}. gioui.org'"
    check "launcher-build: tests skip the screenshots" \
        "$stage | grep -q 'SENGU_GUI_SKIP_SCREENSHOTS=1 go test'"
    check "launcher-build: both builds are smoke-tested with --nonsense" \
        "[ \"\$($stage | grep -c 'sengu-launcher --nonsense')\" -eq 2 ]"
    check "the Gio patch and its README exist" \
        "test -s patches/gio/0001-sengu-transparent-window.patch && test -s patches/gio/0002-sengu-unmap-and-map-again.patch && test -s patches/gio/0004-sengu-modifiers-on-enter.patch && test -s patches/gio/README.md"

    check "sway starts the launcher daemon" \
        "grep -qx 'exec sengu-launcher --daemon' rootfs/sway/etc/sway/config"
    check "i3 starts the launcher daemon" \
        "grep -qx 'exec --no-startup-id sengu-launcher --daemon' rootfs/i3/etc/i3/config"
    check "niri starts the launcher daemon" \
        "grep -qx 'spawn-at-startup \"sengu-launcher\" \"--daemon\"' rootfs/niri/etc/niri/config.kdl"
    check "COSMIC autostarts the launcher daemon" \
        "grep -qx 'Exec=sengu-launcher --daemon' rootfs/cosmic/etc/xdg/autostart/sengu-launcher.desktop && grep -qx 'OnlyShowIn=COSMIC;' rootfs/cosmic/etc/xdg/autostart/sengu-launcher.desktop"
    check "sway: the launcher floats, borderless and sticky" \
        "grep -qxF 'for_window [app_id=\"sengu-launcher\"] floating enable, border none, sticky enable' rootfs/sway/etc/sway/config"
    check "i3: the launcher floats, borderless and sticky" \
        "grep -qxF 'for_window [class=\"sengu-launcher\"] floating enable, border pixel 0, sticky enable' rootfs/i3/etc/i3/config"
    check "niri: the launcher window rule" \
        "tr -d '\n' < rootfs/niri/etc/niri/config.kdl | grep -q 'window-rule {[^}]*match app-id=\"^sengu-launcher\$\"[^}]*open-floating true[^}]*open-focused true[^}]*default-floating-position x=0 y=96 relative-to=\"top\"[^}]*geometry-corner-radius 0[^}]*clip-to-geometry false[^}]*shadow { off; }[^}]*focus-ring { off; }[^}]*border { off; }[^}]*draw-border-with-background false[^}]*}'"
    for f in rootfs/sway/etc/sway/config rootfs/i3/etc/i3/config rootfs/niri/etc/niri/config.kdl; do
        check "$f: Mod+Escape still opens sengu-menu" \
            "grep -E '^[[:space:]]*(bindsym \\\$mod|Mod)\\+Escape' $f | grep -q 'sengu-menu'"
    done
    check "Dockerfile.agent removes the launcher, its lines and autostart" \
        "grep -q 'rm -f /usr/bin/sengu-launcher /etc/xdg/autostart/sengu-launcher.desktop' Dockerfile.agent && grep -qF -- \"sed -i -e '/^# Sengu Launcher, the Super+Esc panel/,/sengu-launcher/d'\" Dockerfile.agent && grep -qF -- \"-e '/^# The launcher is a borderless panel/,/sengu-launcher/d'\" Dockerfile.agent && grep -qF -- \"-e '/sengu-launcher/d' /etc/i3/config\" Dockerfile.agent && grep -qF -- \"grep -qi 'launcher' /etc/i3/config\" Dockerfile.agent && grep -q \"grep -q 'sengu-launcher'\" Dockerfile.agent"
    check "desktop-images.yml and release.yml check the launcher image" \
        "grep -q 'check-launcher.sh \"\${DESKTOP}-desktop:dev\" \"\$DESKTOP\"' .github/workflows/desktop-images.yml && grep -q 'check-launcher.sh \"\${DESKTOP}-desktop:dev\" \"\$DESKTOP\"' .github/workflows/release.yml"
    check "the agent's sed leaves no launcher line or comment in i3's config" \
        "! sed -e '/^# Sengu Launcher, the Super+Esc panel/,/sengu-launcher/d' -e '/^# The launcher is a borderless panel/,/sengu-launcher/d' -e '/sengu-launcher/d' rootfs/i3/etc/i3/config | grep -qi launcher"
    check "agent-gates.yml checks the agent has no launcher" \
        "grep -q 'check-launcher.sh agent-desktop:dev agent' .github/workflows/agent-gates.yml"
    exit "$fail"
fi

[ $# -eq 2 ] || usage
IMAGE="$1"
FLAVOR="$2"
case "$FLAVOR" in sway|i3|cosmic|niri|agent) ;; *) usage ;; esac

run() { docker run --rm --entrypoint sh "$IMAGE" -c "$1"; }
check() {
    local desc="$1"; shift
    if run "$*" >/dev/null 2>&1; then pass "$desc"; else bad "$desc"; fi
}
# Session configuration lines, without comments.
active='grep -rhsv "^[[:space:]]*\(#\|//\)"'

if [ "$FLAVOR" = agent ]; then
    check "agent: no /usr/bin/sengu-launcher" '! test -e /usr/bin/sengu-launcher'
    check "agent: no launcher autostart file" '! test -e /etc/xdg/autostart/sengu-launcher.desktop'
    check "agent: nothing in the session names sengu-launcher" \
        "! $active /etc/i3 /etc/sway /etc/niri /etc/xdg/autostart | grep -q sengu-launcher"
    check "agent: no launcher comment left in the i3 config" \
        "! grep -qi launcher /etc/i3/config"
    exit "$fail"
fi

check "/usr/bin/sengu-launcher is the Gio program" \
    'test -x /usr/bin/sengu-launcher && ldd /usr/bin/sengu-launcher 2>&1 | grep -q libwayland-client'
check "sengu-launcher: its libraries resolve" \
    'test -x /usr/bin/sengu-launcher && ! ldd /usr/bin/sengu-launcher 2>&1 | grep -q "not found"'
if [ "$FLAVOR" = i3 ]; then
    check "i3: the X11 build (links libX11)" 'ldd /usr/bin/sengu-launcher 2>&1 | grep -q libX11'
else
    check "$FLAVOR: the Wayland build (no libX11)" \
        '! ldd /usr/bin/sengu-launcher 2>&1 | grep -q libX11'
fi
check "'sengu-launcher --nonsense' exits 2" \
    'sengu-launcher --nonsense >/dev/null 2>&1; [ $? -eq 2 ]'

case "$FLAVOR" in
    sway)
        check "sway: the daemon starts, one line" \
            "[ \"\$($active /etc/sway | grep -cx 'exec sengu-launcher --daemon')\" -eq 1 ]"
        check "sway: the launcher floats, one rule" \
            "[ \"\$($active /etc/sway | grep -cxF 'for_window [app_id=\"sengu-launcher\"] floating enable, border none, sticky enable')\" -eq 1 ]"
        ;;
    i3)
        check "i3: the daemon starts, one line" \
            "[ \"\$($active /etc/i3 | grep -cx 'exec --no-startup-id sengu-launcher --daemon')\" -eq 1 ]"
        check "i3: the launcher floats, one rule" \
            "[ \"\$($active /etc/i3 | grep -cxF 'for_window [class=\"sengu-launcher\"] floating enable, border pixel 0, sticky enable')\" -eq 1 ]"
        ;;
    niri)
        check "niri: the daemon starts, one line" \
            "[ \"\$($active /etc/niri | grep -cxF 'spawn-at-startup \"sengu-launcher\" \"--daemon\"')\" -eq 1 ]"
        check "niri: the launcher window rule, one" \
            "$active /etc/niri | tr -d '\n' | grep -q 'window-rule {[^}]*match app-id=\"^sengu-launcher\$\"[^}]*open-floating true[^}]*}' && [ \"\$($active /etc/niri | grep -c 'app-id=\"^sengu-launcher\$\"')\" -eq 1 ]"
        ;;
    cosmic)
        check "cosmic: the autostart entry starts the daemon" \
            'grep -qx "Exec=sengu-launcher --daemon" /etc/xdg/autostart/sengu-launcher.desktop'
        ;;
esac
exit "$fail"
