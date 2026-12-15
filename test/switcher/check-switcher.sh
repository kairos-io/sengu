#!/usr/bin/env bash
# The checks are strings that the image's sh runs, on purpose.
# shellcheck disable=SC2016
# Sengu switcher wiring (Alt+Tab): the Docker stages, the key bindings, the
# session lines that start the daemon and the window rules on every desktop;
# none of it on the agent image.
#
#   test/switcher/check-switcher.sh --repo           the tree
#   test/switcher/check-switcher.sh IMAGE FLAVOR     a built image
#
# FLAVOR is sway, i3, cosmic, niri or agent. sway, cosmic and niri get the
# Wayland build (patched Gio, no libX11); i3 the build with X11.
#
# The key above Tab: sway and i3 bind it by keycode (bindcode Mod1+49).
# niri v26.04 and cosmic-comp epoch-1.11.0 match bindings by keysym only, so
# they bind the keysyms that key has on the shipped layouts: grave (us),
# backslash (it), masculine (es). See "The ` key" in
# docs/superpowers/specs/2026-12-09-sengu-switcher-design.md.
set -euo pipefail

usage() { echo "usage: $0 --repo | IMAGE FLAVOR" >&2; exit 2; }
fail=0
pass() { echo "PASS: $*"; }
bad()  { echo "FAIL: $*"; fail=1; }

# The keysyms niri and COSMIC bind for the key above Tab.
above_tab="grave backslash masculine"

if [ "${1:-}" = --repo ]; then
    cd "$(dirname "$0")/../.."
    check() { # check DESC CMD
        if sh -c "$2" >/dev/null 2>&1; then pass "$1"; else bad "$1"; fi
    }
    sway=rootfs/sway/etc/sway/config
    i3=rootfs/i3/etc/i3/config
    niri=rootfs/niri/etc/niri/config.kdl
    auto=rootfs/cosmic/etc/xdg/autostart/sengu-switcher.desktop

    # --- Docker stages ----------------------------------------------------
    stage="awk '/^FROM / { on = (\$NF == \"switcher-build\") } on' Dockerfile"
    check "Dockerfile: switcher-build is built FROM welcome-build" \
        "grep -qx 'FROM welcome-build AS switcher-build' Dockerfile"
    for d in sway cosmic niri i3 server; do
        check "Dockerfile: stage switcher-$d" "grep -qx 'FROM scratch AS switcher-$d' Dockerfile"
    done
    for d in sway cosmic niri; do
        check "Dockerfile: switcher-$d takes the Wayland build" \
            "awk '/^FROM / { on = (\$NF == \"switcher-$d\") } on' Dockerfile | grep -qx 'COPY --from=switcher-build /out/wayland/sengu-switcher /usr/bin/sengu-switcher'"
    done
    check "Dockerfile: switcher-i3 takes the X11 build" \
        "awk '/^FROM / { on = (\$NF == \"switcher-i3\") } on' Dockerfile | grep -qx 'COPY --from=switcher-build /out/x11/sengu-switcher /usr/bin/sengu-switcher'"
    check "Dockerfile: switcher-server is empty" \
        "[ \"\$(awk '/^FROM / { on = (\$NF == \"switcher-server\") } on' Dockerfile | grep -vc '^\(FROM\|#\|\$\)')\" -eq 0 ]"
    check "Dockerfile: switcher-\${DESKTOP} AS switcher" \
        'grep -qxF "FROM switcher-\${DESKTOP} AS switcher" Dockerfile'
    check "Dockerfile: desktop-default copies the switcher stage" \
        "grep -qx 'COPY --from=switcher / /' Dockerfile"
    for p in pkg/launcher pkg/switcher cmd/sengu-switcher; do
        check "switcher-build copies $p" "$stage | grep -q '^COPY $p/ $p/\$'"
    done
    check "switcher-build takes gio-patched's /gio" \
        "$stage | grep -qx 'COPY --from=gio-patched /gio /gio'"
    check "switcher-build: the replace is in its own stage" \
        "$stage | grep -q 'go mod edit -replace gioui.org=/gio'"
    check "switcher-build: the tests run on stock Gio, before the replace" \
        "$stage | grep -q 'SENGU_GUI_SKIP_SCREENSHOTS=1 go test -tags nox11,novulkan ./cmd/sengu-switcher ./pkg/switcher' && [ \"\$($stage | grep -n 'go test' | cut -d: -f1)\" -lt \"\$($stage | grep -n 'COPY --from=gio-patched' | cut -d: -f1)\" ]"
    check "switcher-build: the Wayland build takes sengugio,nox11,novulkan" \
        "$stage | grep -q 'go build -tags sengugio,nox11,novulkan .* -o /out/wayland/sengu-switcher ./cmd/sengu-switcher'"
    check "switcher-build: the X11 build takes novulkan and never sengugio" \
        "$stage | grep -q 'go build -tags novulkan .* -o /out/x11/sengu-switcher ./cmd/sengu-switcher' && ! $stage | grep 'x11/sengu-switcher ' | grep -q sengugio"
    check "switcher-build: both builds are smoke-tested with --nonsense" \
        "[ \"\$($stage | grep -c 'sengu-switcher --nonsense')\" -eq 2 ]"
    check "sengu-applets installs the COSMIC helper to /usr/libexec" \
        "grep -q 'test -x /cosmic/usr/libexec/sengu-switcher-cosmic' Dockerfile"

    # --- sway -------------------------------------------------------------
    check "sway starts the switcher daemon" \
        "grep -qx 'exec sengu-switcher --daemon' $sway"
    check "sway: Alt+Tab is sengu switcher next" \
        "grep -Eqx 'bindsym Mod1\+Tab +exec sengu switcher next' $sway"
    check "sway: Alt+Shift+Tab is sengu switcher previous" \
        "grep -Eqx 'bindsym Mod1\+Shift\+Tab +exec sengu switcher previous' $sway"
    check "sway: Alt+keycode 49 is sengu switcher app-windows" \
        "grep -Eqx 'bindcode Mod1\+49 +exec sengu switcher app-windows' $sway"
    check "sway: the switcher floats, borderless and sticky" \
        "grep -qxF 'for_window [app_id=\"sengu-switcher\"] floating enable, border none, sticky enable' $sway"

    # --- i3 ---------------------------------------------------------------
    check "i3 starts the switcher daemon" \
        "grep -qx 'exec --no-startup-id sengu-switcher --daemon' $i3"
    check "i3: Alt+Tab is sengu switcher next" \
        "grep -Eqx 'bindsym Mod1\+Tab +exec --no-startup-id sengu switcher next' $i3"
    check "i3: Alt+Shift+Tab is sengu switcher previous" \
        "grep -Eqx 'bindsym Mod1\+Shift\+Tab +exec --no-startup-id sengu switcher previous' $i3"
    check "i3: Alt+keycode 49 is sengu switcher app-windows" \
        "grep -Eqx 'bindcode Mod1\+49 +exec --no-startup-id sengu switcher app-windows' $i3"
    check "i3: the switcher floats, borderless and sticky" \
        "grep -qxF 'for_window [class=\"sengu-switcher\"] floating enable, border pixel 0, sticky enable' $i3"

    # --- niri -------------------------------------------------------------
    check "niri starts the switcher daemon" \
        "grep -qx 'spawn-at-startup \"sengu-switcher\" \"--daemon\"' $niri"
    check "niri: Alt+Tab is sengu switcher next" \
        "grep -Eq '^ +Alt\+Tab( [^{]*)? \{ spawn \"sengu\" \"switcher\" \"next\"; \}\$' $niri"
    check "niri: Alt+Shift+Tab is sengu switcher previous" \
        "grep -Eq '^ +Alt\+Shift\+Tab( [^{]*)? \{ spawn \"sengu\" \"switcher\" \"previous\"; \}\$' $niri"
    for k in $above_tab; do
        check "niri: Alt+$k is sengu switcher app-windows" \
            "grep -Eq '^ +Alt\+$k( [^{]*)? \{ spawn \"sengu\" \"switcher\" \"app-windows\"; \}\$' $niri"
    done
    check "niri: no Noctalia window-switcher left" \
        "! grep -q 'window-switcher' $niri"
    check "niri: its own recent-windows switcher is off" \
        "tr -d '\n' < $niri | grep -q 'recent-windows {[[:space:]]*off[[:space:]]*}'"
    check "niri: the switcher window rule" \
        "tr -d '\n' < $niri | grep -q 'window-rule {[^}]*match app-id=\"^sengu-switcher\$\"[^}]*open-floating true[^}]*open-focused true[^}]*geometry-corner-radius 0[^}]*clip-to-geometry false[^}]*shadow { off; }[^}]*focus-ring { off; }[^}]*border { off; }[^}]*draw-border-with-background false[^}]*}'"

    # --- COSMIC -----------------------------------------------------------
    check "COSMIC autostarts the switcher daemon" \
        "grep -qx 'Exec=sengu-switcher --daemon' $auto && grep -qx 'OnlyShowIn=COSMIC;' $auto && grep -qx 'NoDisplay=true' $auto"
    check "Dockerfile: COSMIC's WindowSwitcher runs sengu switcher next" \
        "grep -qF 's/WindowSwitcher: \"cosmic-launcher alt-tab\"/WindowSwitcher: \"sengu switcher next\"/' Dockerfile"
    check "Dockerfile: COSMIC's WindowSwitcherPrevious runs sengu switcher previous" \
        "grep -qF 's/WindowSwitcherPrevious: \"cosmic-launcher shift-alt-tab\"/WindowSwitcherPrevious: \"sengu switcher previous\"/' Dockerfile"
    check "Dockerfile: the build fails when the switcher actions do not change" \
        "grep -qF 'grep -qF '\"'\"'WindowSwitcher: \"sengu switcher next\",'\"'\"' \"\$f\"' Dockerfile && grep -qF 'grep -qF '\"'\"'WindowSwitcherPrevious: \"sengu switcher previous\",'\"'\"' \"\$f\"' Dockerfile && grep -qF '! grep -q '\"'\"'cosmic-launcher.*alt-tab'\"'\"' \"\$f\"' Dockerfile"
    for k in $above_tab; do
        check "Dockerfile: COSMIC binds Alt+$k to sengu switcher app-windows, once" \
            "grep -qF '(modifiers: [Alt], key: \"$k\"): Spawn(\"sengu switcher app-windows\"),' Dockerfile && grep -qF '[ \"\$(grep -cF '\"'\"'(modifiers: [Alt], key: \"$k\")'\"'\"' \"\$f\")\" -eq 1 ]' Dockerfile"
    done
    for p in patches/cosmic/cosmic-comp/0008-sengu-launcher-placement.patch \
             patches/cosmic/cosmic-comp/0009-sengu-launcher-not-a-toplevel.patch; do
        check "$p also matches the app id sengu-switcher" \
            "grep -q '^+.*\"sengu-switcher\"' $p"
    done
    check "cosmic-comp unmaps a hidden window, so the panel maps on top again" \
        "grep -q '^+.*fn toplevel_unmapped' patches/cosmic/cosmic-comp/0011-sengu-unmap-toplevel.patch"
    check "tools/shortcuts-cosmic.txt ties Alt+\` to the Dockerfile" \
        "grep -qF '(modifiers: [Alt], key: \"grave\"): Spawn(\"sengu switcher app-windows\"),' tools/shortcuts-cosmic.txt"

    # --- shortcut sheets --------------------------------------------------
    for d in sway i3 niri cosmic; do
        f=rootfs/$d/usr/share/sengu/shortcuts.txt
        check "$d: the sheet lists Alt + Tab" "grep -qP '\tAlt \+ Tab( |\t)' $f"
        check "$d: the sheet lists Alt + \`" "grep -qP '\tAlt \+ \`( |\t)' $f"
    done

    # --- agent ------------------------------------------------------------
    check "Dockerfile.agent removes the switcher, its helper, autostart and lines" \
        "grep -q 'rm -f /usr/bin/sengu-switcher /usr/libexec/sengu-switcher-cosmic /etc/xdg/autostart/sengu-switcher.desktop' Dockerfile.agent && grep -qF -- \"-e '/sengu-switcher/d'\" Dockerfile.agent && grep -qF -- \"-e '/sengu switcher/d'\" Dockerfile.agent && grep -qF -- \"! grep -qi 'switcher' /etc/i3/config\" Dockerfile.agent"
    check "the agent's sed leaves no switcher line or comment in i3's config" \
        "! sed -e '/^# The window switcher on Alt+Tab/,/sengu-switcher/d' -e '/^# The switcher is a borderless panel/,/sengu-switcher/d' -e '/^# Alt+Tab: the window switcher/,/sengu switcher app-windows/d' -e '/sengu-switcher/d' -e '/sengu switcher/d' $i3 | grep -qi switcher"
    check "the agent's sed command is the one the check runs" \
        "grep -qF \"sed -i -e '/^# The window switcher on Alt+Tab/,/sengu-switcher/d'\" Dockerfile.agent && grep -qF \"-e '/^# The switcher is a borderless panel/,/sengu-switcher/d'\" Dockerfile.agent && grep -qF \"-e '/^# Alt+Tab: the window switcher/,/sengu switcher app-windows/d'\" Dockerfile.agent"

    # --- CI -----------------------------------------------------------------
    check "ci.yml runs this check" \
        "grep -q 'test/switcher/check-switcher.sh --repo' .github/workflows/ci.yml"
    check "ci.yml runs the i3 grab test under xvfb-run" \
        "grep -q 'xvfb-run' .github/workflows/ci.yml && grep -q 'TestX11ConnGrabsAndReadsKeys' .github/workflows/ci.yml"
    check "desktop-images.yml and release.yml check the switcher image" \
        "grep -q 'check-switcher.sh \"\${DESKTOP}-desktop:dev\" \"\$DESKTOP\"' .github/workflows/desktop-images.yml && grep -q 'check-switcher.sh \"\${DESKTOP}-desktop:dev\" \"\$DESKTOP\"' .github/workflows/release.yml"
    check "agent-gates.yml checks the agent has no switcher" \
        "grep -q 'check-switcher.sh agent-desktop:dev agent' .github/workflows/agent-gates.yml"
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
    check "agent: no /usr/bin/sengu-switcher" '! test -e /usr/bin/sengu-switcher'
    check "agent: no COSMIC helper" '! test -e /usr/libexec/sengu-switcher-cosmic'
    check "agent: no switcher autostart file" '! test -e /etc/xdg/autostart/sengu-switcher.desktop'
    check "agent: nothing in the session names the switcher" \
        "! $active /etc/i3 /etc/sway /etc/niri /etc/xdg/autostart | grep -q -e sengu-switcher -e 'sengu switcher'"
    check "agent: no switcher comment left in the i3 config" \
        "! grep -qi switcher /etc/i3/config"
    exit "$fail"
fi

check "/usr/bin/sengu-switcher is the Gio program" \
    'test -x /usr/bin/sengu-switcher && ldd /usr/bin/sengu-switcher 2>&1 | grep -q libwayland-client'
check "sengu-switcher: its libraries resolve" \
    'test -x /usr/bin/sengu-switcher && ! ldd /usr/bin/sengu-switcher 2>&1 | grep -q "not found"'
if [ "$FLAVOR" = i3 ]; then
    check "i3: the X11 build (links libX11)" 'ldd /usr/bin/sengu-switcher 2>&1 | grep -q libX11'
else
    check "$FLAVOR: the Wayland build (no libX11)" \
        '! ldd /usr/bin/sengu-switcher 2>&1 | grep -q libX11'
fi
check "'sengu-switcher --nonsense' exits 2" \
    'sengu-switcher --nonsense >/dev/null 2>&1; [ $? -eq 2 ]'
check "'sengu switcher --nonsense' exits 2 (the CLI the bindings call)" \
    'sengu switcher --nonsense >/dev/null 2>&1; [ $? -eq 2 ]'

case "$FLAVOR" in
    sway)
        check "sway: the daemon starts, one line" \
            "[ \"\$($active /etc/sway | grep -cx 'exec sengu-switcher --daemon')\" -eq 1 ]"
        check "sway: Alt+Tab, Alt+Shift+Tab and Alt+keycode 49, once each" \
            "[ \"\$($active /etc/sway | grep -cE '^(bindsym Mod1\+Tab +exec sengu switcher next|bindsym Mod1\+Shift\+Tab +exec sengu switcher previous|bindcode Mod1\+49 +exec sengu switcher app-windows)\$')\" -eq 3 ]"
        check "sway: the switcher floats, one rule" \
            "[ \"\$($active /etc/sway | grep -cxF 'for_window [app_id=\"sengu-switcher\"] floating enable, border none, sticky enable')\" -eq 1 ]"
        ;;
    i3)
        check "i3: the daemon starts, one line" \
            "[ \"\$($active /etc/i3 | grep -cx 'exec --no-startup-id sengu-switcher --daemon')\" -eq 1 ]"
        check "i3: Alt+Tab, Alt+Shift+Tab and Alt+keycode 49, once each" \
            "[ \"\$($active /etc/i3 | grep -cE '^(bindsym Mod1\+Tab +exec --no-startup-id sengu switcher next|bindsym Mod1\+Shift\+Tab +exec --no-startup-id sengu switcher previous|bindcode Mod1\+49 +exec --no-startup-id sengu switcher app-windows)\$')\" -eq 3 ]"
        check "i3: the switcher floats, one rule" \
            "[ \"\$($active /etc/i3 | grep -cxF 'for_window [class=\"sengu-switcher\"] floating enable, border pixel 0, sticky enable')\" -eq 1 ]"
        ;;
    niri)
        check "niri: the daemon starts, one line" \
            "[ \"\$($active /etc/niri | grep -cxF 'spawn-at-startup \"sengu-switcher\" \"--daemon\"')\" -eq 1 ]"
        check "niri: the switcher keys, five binds" \
            "[ \"\$($active /etc/niri | grep -c 'spawn \"sengu\" \"switcher\"')\" -eq 5 ]"
        check "niri: no Noctalia window-switcher" \
            "! $active /etc/niri | grep -q window-switcher"
        check "niri: the switcher window rule, one" \
            "$active /etc/niri | tr -d '\n' | grep -q 'window-rule {[^}]*match app-id=\"^sengu-switcher\$\"[^}]*open-floating true[^}]*}' && [ \"\$($active /etc/niri | grep -c 'app-id=\"^sengu-switcher\$\"')\" -eq 1 ]"
        ;;
    cosmic)
        check "cosmic: the autostart entry starts the daemon" \
            'grep -qx "Exec=sengu-switcher --daemon" /etc/xdg/autostart/sengu-switcher.desktop'
        check "cosmic: the helper is in /usr/libexec" \
            'test -x /usr/libexec/sengu-switcher-cosmic'
        check "cosmic: Alt+Tab and Alt+Shift+Tab run sengu switcher" \
            'f=/usr/share/cosmic/com.system76.CosmicSettings.Shortcuts/v1/system_actions; grep -qF "WindowSwitcher: \"sengu switcher next\"," "$f" && grep -qF "WindowSwitcherPrevious: \"sengu switcher previous\"," "$f" && ! grep -q "cosmic-launcher .*alt-tab" "$f"'
        for k in $above_tab; do
            check "cosmic: Alt+$k runs sengu switcher app-windows, once" \
                "f=/usr/share/cosmic/com.system76.CosmicSettings.Shortcuts/v1/defaults; [ \"\$(grep -cF '(modifiers: [Alt], key: \"$k\")' \"\$f\")\" -eq 1 ] && grep -qF '(modifiers: [Alt], key: \"$k\"): Spawn(\"sengu switcher app-windows\"),' \"\$f\""
        done
        ;;
esac
exit "$fail"
