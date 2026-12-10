#!/usr/bin/env bash
# Sengu keyboard shortcuts wiring (System page, Keyboard shortcuts): the
# include of the user's shortcuts file on each desktop, the list of keys the
# desktop already binds, and the generator being current.
#
#   test/shortcuts/check-shortcuts.sh --repo
set -euo pipefail

[ "${1:-}" = --repo ] || { echo "usage: $0 --repo" >&2; exit 2; }
cd "$(dirname "$0")/../.."
fail=0
pass() { echo "PASS: $*"; }
bad()  { echo "FAIL: $*"; fail=1; }
check() { # check DESC CMD
    if sh -c "$2" >/dev/null 2>&1; then pass "$1"; else bad "$1"; fi
}

check "sway includes the user's shortcuts" \
    "grep -qx 'include ~/.config/sway/sengu-shortcuts.conf' rootfs/sway/etc/sway/config"
check "i3 includes the user's shortcuts" \
    "grep -qx 'include ~/.config/i3/sengu-shortcuts.conf' rootfs/i3/etc/i3/config"
check "niri includes the user's shortcuts, optional" \
    "grep -qx 'include optional=true \"~/.config/niri/sengu-shortcuts.kdl\"' rootfs/niri/etc/niri/config.kdl"
# start-desktop creates the include file before i3 runs (i3 skips a missing
# include, so this only keeps the empty file where Sengu writes it).
check "i3 start-desktop creates the include file before exec i3" \
    "awk '/sengu-shortcuts.conf/ && /: >/ { t = NR } /^[[:space:]]*exec .*i3 / && !e { e = NR } END { exit !(t && e && t < e) }' rootfs/i3/usr/bin/start-desktop"
check "the agent image drops the i3 include" \
    "grep -q \"sengu-shortcuts\" Dockerfile.agent"

for v in sway i3 niri; do
    f=rootfs/$v/usr/share/sengu/bindings.txt
    check "$v bindings.txt has combos" \
        "[ \"\$(grep -vc '^#' $f)\" -gt 10 ]"
done
check "sway bindings.txt has Super+Return" "grep -qx 'Super+Return' rootfs/sway/usr/share/sengu/bindings.txt"
check "i3 bindings.txt has Super+Return" "grep -qx 'Super+Return' rootfs/i3/usr/share/sengu/bindings.txt"
check "niri bindings.txt has a Super+ entry" "grep -q '^Super+' rootfs/niri/usr/share/sengu/bindings.txt"
check "cosmic has no bindings.txt" "[ ! -e rootfs/cosmic/usr/share/sengu/bindings.txt ]"
check "gen-shortcuts.py --check" "python3 tools/gen-shortcuts.py --check"

if command -v sway >/dev/null 2>&1; then
    check "sway -C accepts the config" "sway -C -c rootfs/sway/etc/sway/config"
fi

[ "$fail" -eq 0 ] || exit 1
echo "all shortcut checks passed"
