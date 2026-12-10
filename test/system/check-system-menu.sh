#!/bin/sh
# The fakes are scripts written out in single quotes, on purpose.
# shellcheck disable=SC2016
# Tests for how the Sengu menu reaches Sengu System, and its wiring.
#
#   test/system/check-system-menu.sh
#
# Runs itself in an alpine container (it writes /etc/sengu/session), with
# fakes for sengu, sengu-system, sengu-pick and the terminal. It
# checks:
#   1. with sengu-system installed, Update, Extensions, Backup, Recovery
#      key, Install apps and System open `sengu system PAGE`, and the
#      menu lists "System";
#   2. without it (the agent image), Update still opens the terminal flow
#      and "System" is not listed;
#   3. the wiring: the Dockerfile builds and copies it for every variant,
#      the agent removes it, sway, i3 and niri float it, the desktop file,
#      the page names (look and shortcuts among them).
set -u

repo="$(cd "$(dirname "$0")/../.." && pwd)"

if [ "${1:-}" != --inside ]; then
    exec docker run --rm -v "$repo:/src:ro" alpine:3.22 sh /src/test/system/check-system-menu.sh --inside
fi

fail=0
ok()  { echo "ok: $*"; }
err() { echo "FAIL: $*"; fail=1; }
expect() {
    if [ "$2" = "$3" ]; then ok "$1"; else err "$1: got [$2], want [$3]"; fi
}

T=$(mktemp -d)
B="$T/bin"
mkdir -p "$B" /etc/sengu
export T
PATH="$B:$PATH"
printf 'DESKTOP_NAME=Sway\n' > /etc/sengu/session

fake() { printf '#!/bin/sh\n%s\n' "$2" > "$B/$1"; chmod +x "$B/$1"; }
fake sengu 'echo "sengu $*" > "$T/ran"'
fake sengu-system 'exit 0'
fake sengu-recovery 'exit 0'
fake restic 'exit 0'
# sengu-pick: records its input, picks line $T/choice or cancels.
fake sengu-pick 'cat > "$T/pick.in"
[ -f "$T/choice" ] || exit 1
sed -n "$(cat "$T/choice")p" "$T/pick.in"'
# foot --app-id=floatterm sh -c CMD: records CMD.
fake foot 'shift 3; printf "%s\n" "$1" > "$T/term"'
touch /etc/sengu/encryption

entry() {
    rm -f "$T/ran" "$T/term"
    "$repo/rootfs/common/usr/bin/sengu-menu" "$1"
    i=0; while [ ! -s "$T/ran" ] && [ ! -s "$T/term" ] && [ $i -lt 20 ]; do sleep 0.05; i=$((i + 1)); done
    cat "$T/ran" 2>/dev/null
}

expect "Update opens the Updates page" "$(entry Update)" "sengu system updates"
expect "Extensions opens its page" "$(entry Extensions)" "sengu system extensions"
expect "Backup opens its page" "$(entry Backup)" "sengu system backup"
expect "Recovery key opens the Security page" "$(entry 'Recovery key')" "sengu system security"
expect "System opens the app" "$(entry System)" "sengu system updates"
expect "Install apps opens the Apps page" "$(entry 'Install apps')" "sengu system apps"
# Bluetooth: Sengu System's page on sway, i3 and COSMIC; niri keeps the
# Noctalia panel as its quick path.
fake sengu-bluetooth-menu 'echo "bluetooth-menu" > "$T/ran"'
fake noctalia 'echo "noctalia $*" > "$T/ran"'
expect "Bluetooth opens its page on Sway" "$(entry Bluetooth)" "sengu system bluetooth"
printf 'DESKTOP_NAME=COSMIC\n' > /etc/sengu/session
expect "Bluetooth opens its page on COSMIC" "$(entry Bluetooth)" "sengu system bluetooth"
printf 'DESKTOP_NAME=niri\n' > /etc/sengu/session
expect "Bluetooth keeps the Noctalia panel on niri" "$(entry Bluetooth)" "noctalia msg panel-open control-center bluetooth"
printf 'DESKTOP_NAME=Sway\n' > /etc/sengu/session
# The quick menu's Settings item opens the page (the agent image has none).
fake bluetoothctl 'case "$1" in show) printf "Controller 00:11:22:33:44:55 (public)\n\tPowered: yes\n" ;; esac'
fake sengu-pick 'cat > "$T/pick.in"
grep -x "  Settings…" "$T/pick.in" | head -n 1'
rm -f "$T/ran"
"$repo/rootfs/common/usr/bin/sengu-bluetooth-menu" >/dev/null 2>&1
expect "the Bluetooth menu has Settings…" "$(cat "$T/ran" 2>/dev/null)" "sengu system bluetooth"
fake sengu-pick 'cat > "$T/pick.in"
[ -f "$T/choice" ] || exit 1
sed -n "$(cat "$T/choice")p" "$T/pick.in"'
rm -f "$T/choice"
SENGU_MENU_LIST=1 "$repo/rootfs/common/usr/bin/sengu-menu" >/dev/null 2>&1
expect "the menu lists System" "$(cut -f1 "$T/pick.in" | grep -c '^System$')" 1
expect "the menu lists Install apps with the app alone" "$(cut -f1 "$T/pick.in" | grep -c '^Install apps$')" 1

# The live desktop: "Install Sengu" is the first entry, and opens the
# launcher. Not live: no such entry.
fake sengu-live-install 'echo "sengu-live-install" > "$T/ran"'
rm -f "$T/choice"
SENGU_MENU_LIST=1 "$repo/rootfs/common/usr/bin/sengu-menu" >/dev/null 2>&1
expect "not live: no Install Sengu entry" "$(cut -f1 "$T/pick.in" | grep -c '^Install Sengu$')" 0
: > "$T/live-marker"
SENGU_MENU_LIST=1 SENGU_LIVE_MARKER="$T/live-marker" "$repo/rootfs/common/usr/bin/sengu-menu" >/dev/null 2>&1
expect "live: Install Sengu is the first entry" "$(cut -f1 "$T/pick.in" | head -n 1)" "Install Sengu"
rm -f "$T/ran"
SENGU_LIVE_MARKER="$T/live-marker" "$repo/rootfs/common/usr/bin/sengu-menu" "Install Sengu"
expect "live: the entry runs sengu-live-install" "$(cat "$T/ran" 2>/dev/null)" "sengu-live-install"
rm -f "$B/sengu-live-install"

# Without the app: the terminal flows, and no System entry.
rm "$B/sengu-system"
echo 1 > "$T/choice"
rm -f "$T/ran" "$T/term"
"$repo/rootfs/common/usr/bin/sengu-menu" Update
i=0; while [ ! -s "$T/term" ] && [ $i -lt 20 ]; do sleep 0.05; i=$((i + 1)); done
expect "without the app, Update checks in a terminal" "$(sed 's/;.*//' "$T/term" 2>/dev/null)" "sengu status"
rm -f "$T/choice"
SENGU_MENU_LIST=1 "$repo/rootfs/common/usr/bin/sengu-menu" >/dev/null 2>&1
expect "without the app, no System entry" "$(cut -f1 "$T/pick.in" | grep -c '^System$')" 0
expect "without the app or Sengu Welcome (the agent), no Install apps" "$(cut -f1 "$T/pick.in" | grep -c '^Install apps$')" 0

# --- wiring -----------------------------------------------------------------
D=/src/Dockerfile
for v in sway cosmic niri; do
    expect "$v gets the Wayland build" "$(grep -A1 "^FROM scratch AS system-$v\$" $D | grep -c '/out/wayland/sengu-system /usr/bin/sengu-system')" 1
done
expect "i3 gets the X11 build" "$(grep -A1 '^FROM scratch AS system-i3$' $D | grep -c '/out/x11/sengu-system /usr/bin/sengu-system')" 1
expect "the desktop stage copies the variant's build" "$(grep -c '^COPY --from=system / /$' $D)" 1
expect "the agent removes the app" "$(grep -c 'rm -f /usr/bin/sengu-system' /src/Dockerfile.agent)" 1
expect "sway floats it" "$(grep -c '^for_window \[app_id="sengu-system"\] floating enable$' /src/rootfs/sway/etc/sway/config)" 1
expect "i3 floats it" "$(grep -c '^for_window \[class="sengu-system"\] floating enable$' /src/rootfs/i3/etc/i3/config)" 1
expect "niri floats it" "$(grep -c 'match app-id="^sengu-system\$"' /src/rootfs/niri/etc/niri/config.kdl)" 1
# The page names `sengu system PAGE` takes: Look & feel (COSMIC only)
# is "look", listed after Desktop & image, and in sengu's help.
expect "Sengu System has a look page" "$(grep -c '^	PageLook  *Page = "look"$' /src/cmd/sengu-system/args.go)" 1
expect "the look page follows desktop" "$(grep -c 'PageDesktop, PageLook, PageShortcuts, PageExtensions' /src/cmd/sengu-system/args.go)" 1
expect "sengu's help names the look page" "$(grep -c 'pages: apps, updates, desktop, look,' /src/cmd/sengu/main.go)" 1
# Keyboard shortcuts is "shortcuts", after Look & feel, in sengu's help
# and in the Sengu Launcher's list of pages.
expect "Sengu System has a shortcuts page" "$(grep -c '^	PageShortcuts  *Page = "shortcuts"$' /src/cmd/sengu-system/args.go)" 1
expect "sengu's help names the shortcuts page" "$(grep -c '^ *shortcuts, extensions, backup' /src/cmd/sengu/main.go)" 1
expect "the launcher lists the shortcuts page" "$(grep -c '{"shortcuts", i18n.Mark("Keyboard shortcuts")' /src/pkg/launcher/settings.go)" 1
expect "the launchers list it" "$(grep -c '^Exec=sengu-system$' /src/rootfs/common/usr/share/applications/sengu-system.desktop)" 1
expect "the polkit file declares the backup action" "$(grep -c '<action id="io.kairos.sengu-update.backup">' /src/rootfs/common/usr/share/polkit-1/actions/io.kairos.sengu-update.policy)" 1
for a in users restore firewall; do
    expect "the polkit file declares the $a action" "$(grep -c "<action id=\"io.kairos.sengu-update.$a\">" /src/rootfs/common/usr/share/polkit-1/actions/io.kairos.sengu-update.policy)" 1
done

rm -rf "$T"
[ "$fail" -eq 0 ] && echo "all system menu tests passed"
exit "$fail"
