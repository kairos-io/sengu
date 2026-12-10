#!/usr/bin/env bash
# The Main channel's images: scripts/publish-main.sh, which desktop-images.yml
# runs after a flavor's checks on a push to main, and the stamp a main build
# carries.
#
#   test/update/check-publish-main.sh --repo
#
# The script runs with DRY_RUN=1: docker, gh and push-image are shell
# functions over the files in PUBLISH_MAIN_FAKE_DIR, so nothing reaches a
# registry. Then the workflow wiring, and the two other parsers of a stamp held
# to pkg/isorelease's: the script's, and the Makefile's, which gives
# kairos-init v0.0.0-main.<run> (`make -n image`, nothing is built).
# The checks quote the workflow's own ${{ }} and $VAR text, and run the
# helpers through check():
# shellcheck disable=SC2016,SC2317
set -euo pipefail
cd "$(dirname "$0")/../.."

[ "${1:-}" = "--repo" ] || { echo "usage: $0 --repo" >&2; exit 2; }

fail=0
pass() { echo "PASS: $*"; }
bad()  { echo "FAIL: $*"; fail=1; }
check() { # check DESC CMD...
    local d="$1"; shift
    if "$@" >/dev/null 2>&1; then pass "$d"; else bad "$d"; fi
}
has() { grep -qF -- "$2" <<<"$1"; }    # has TEXT FIXED-STRING
has_re() { grep -q -- "$2" <<<"$1"; }  # has_re TEXT REGEXP

script=scripts/publish-main.sh
wf=.github/workflows/desktop-images.yml
repo=ghcr.io/kairos-io/sengu
old=sha256:$(printf 'a%.0s' {1..64})
new=sha256:$(printf 'b%.0s' {1..64})
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# fake NAME [CURRENT_VERSION] -> a fake directory. With CURRENT_VERSION the
# registry has sway-main at $old with that version label.
fake() {
    local d="$tmp/$1"
    mkdir -p "$d"
    [ -z "${2:-}" ] || echo "$old $2" >"$d/current"
    echo "$new" >"$d/new-digest"
    # After the push: the old digest is untagged, the new one is sway-main.
    printf '[{"id":11,"name":"%s","metadata":{"container":{"tags":[]}}},{"id":22,"name":"%s","metadata":{"container":{"tags":["sway-main"]}}}]\n' \
        "$old" "$new" >"$d/versions.json"
    : >"$d/log"
    echo "$d"
}
# publish DIR STAMP -> runs the script; its output in DIR/out, status in DIR/rc.
publish() {
    local d="$1" rc=0
    DRY_RUN=1 RETRY_DELAY=0 PUBLISH_MAIN_FAKE_DIR="$d" GITHUB_STEP_SUMMARY="$d/summary" \
        bash "$script" "$repo" sway sway-desktop:dev "$2" >"$d/out" 2>&1 || rc=$?
    echo "$rc" >"$d/rc"
}
rc() { cat "$1/rc"; }

check "the script exists" test -f "$script"

d=$(fake none)
publish "$d" main-6-20261210-3f01840
check "no current tag: exit 0" test "$(rc "$d")" = 0
check "no current tag: it tags the local image" grep -qx "tag sway-desktop:dev $repo:sway-main" "$d/log"
check "no current tag: it pushes $repo:sway-main" grep -qx "push $repo:sway-main" "$d/log"
check "no current tag: it deletes nothing" bash -c "! grep -q '^delete' '$d/log'"

d=$(fake newer main-5-20261209-1111111)
publish "$d" main-6-20261210-3f01840
check "main-5 to main-6: exit 0" test "$(rc "$d")" = 0
check "main-5 to main-6: it pushes" grep -qx "push $repo:sway-main" "$d/log"
check "main-5 to main-6: it deletes the old digest's version" grep -qx "delete /orgs/kairos-io/packages/container/sengu/versions/11" "$d/log"
check "main-5 to main-6: it deletes only that one" test "$(grep -c '^delete' "$d/log")" = 1
push_at="$(grep -n "^push" "$d/log" | cut -d: -f1 || true)"
del_at="$(grep -n "^delete" "$d/log" | cut -d: -f1 || true)"
check "main-5 to main-6: the push comes before the delete" test "${push_at:-9}" -lt "${del_at:-0}"

d=$(fake older main-7-20261211-2222222)
publish "$d" main-6-20261210-3f01840
check "main-7 then main-6: exit 0" test "$(rc "$d")" = 0
check "main-7 then main-6: no push" bash -c "! grep -q '^push' '$d/log'"
check "main-7 then main-6: no tag" bash -c "! grep -q '^tag' '$d/log'"
check "main-7 then main-6: no delete" bash -c "! grep -q '^delete' '$d/log'"
check "main-7 then main-6: says skip" grep -q 'skip: main-7-20261211-2222222 is newer' "$d/out"
check "main-7 then main-6: the step summary says skip" grep -q 'skip: main-7-20261211-2222222 is newer' "$d/summary"

d=$(fake same main-6-20261210-3f01840)
publish "$d" main-6-20261210-3f01840
check "the same run again (a re-run): it pushes" grep -qx "push $repo:sway-main" "$d/log"

d=$(fake tagged main-5-20261209-1111111)
printf '[{"id":11,"name":"%s","metadata":{"container":{"tags":["v0.4.0-sway"]}}},{"id":22,"name":"%s","metadata":{"container":{"tags":["sway-main"]}}}]\n' \
    "$old" "$new" >"$d/versions.json"
publish "$d" main-6-20261210-3f01840
check "old digest with another tag: exit 0" test "$(rc "$d")" = 0
check "old digest with another tag: it pushes" grep -qx "push $repo:sway-main" "$d/log"
check "old digest with another tag: no delete" bash -c "! grep -q '^delete' '$d/log'"

d=$(fake samedigest main-5-20261209-1111111)
echo "$old" >"$d/new-digest"
publish "$d" main-6-20261210-3f01840
check "the push gives the old digest: no delete" bash -c "! grep -q '^delete' '$d/log'"

d=$(fake delfail main-5-20261209-1111111)
: >"$d/delete-fails"
publish "$d" main-6-20261210-3f01840
check "a failed delete: exit 0" test "$(rc "$d")" = 0
check "a failed delete: a ::warning::" grep -q '^::warning::' "$d/out"

# ---- an index: its child manifests are GHCR versions of their own ----
c1=sha256:$(printf 'c%.0s' {1..64})
c2=sha256:$(printf 'd%.0s' {1..64})
c3=sha256:$(printf 'e%.0s' {1..64})
# index_fake NAME -> a fake whose old sway-main is an index of $c1 (amd64) and
# $c2 (the attestation), each an untagged package version. The new image is a
# plain manifest unless the caller writes its raw-<hex>.
index_fake() {
    local d
    d=$(fake "$1" main-5-20261209-1111111)
    printf '{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[{"digest":"%s","platform":{"architecture":"amd64","os":"linux"}},{"digest":"%s","platform":{"architecture":"unknown","os":"unknown"}}]}\n' \
        "$c1" "$c2" >"$d/raw-${old#sha256:}"
    printf '[{"id":11,"name":"%s","metadata":{"container":{"tags":[]}}},{"id":12,"name":"%s","metadata":{"container":{"tags":[]}}},{"id":13,"name":"%s","metadata":{"container":{"tags":[]}}},{"id":22,"name":"%s","metadata":{"container":{"tags":["sway-main"]}}}]\n' \
        "$old" "$c1" "$c2" "$new" >"$d/versions.json"
    echo "$d"
}
d=$(index_fake index)
publish "$d" main-6-20261210-3f01840
check "an index: exit 0" test "$(rc "$d")" = 0
check "an index: it deletes the index" grep -qx "delete /orgs/kairos-io/packages/container/sengu/versions/11" "$d/log"
check "an index: it deletes its amd64 manifest" grep -qx "delete /orgs/kairos-io/packages/container/sengu/versions/12" "$d/log"
check "an index: it deletes its attestation manifest" grep -qx "delete /orgs/kairos-io/packages/container/sengu/versions/13" "$d/log"
check "an index: three deletes" test "$(grep -c '^delete' "$d/log")" = 3
push_at="$(grep -n "^push" "$d/log" | cut -d: -f1 || true)"
first_del="$(grep -n "^delete" "$d/log" | head -n 1 | cut -d: -f1 || true)"
check "an index: the push comes before every delete" test "${push_at:-9}" -lt "${first_del:-0}"
check "an index: the index goes before its manifests" \
    test "$(grep '^delete' "$d/log" | head -n 1)" = "delete /orgs/kairos-io/packages/container/sengu/versions/11"

d=$(index_fake childtagged)
printf '[{"id":11,"name":"%s","metadata":{"container":{"tags":[]}}},{"id":12,"name":"%s","metadata":{"container":{"tags":[]}}},{"id":13,"name":"%s","metadata":{"container":{"tags":["keep-me"]}}},{"id":22,"name":"%s","metadata":{"container":{"tags":["sway-main"]}}}]\n' \
    "$old" "$c1" "$c2" "$new" >"$d/versions.json"
publish "$d" main-6-20261210-3f01840
check "an index with a tagged manifest: exit 0" test "$(rc "$d")" = 0
check "an index with a tagged manifest: it deletes the untagged one" grep -qx "delete /orgs/kairos-io/packages/container/sengu/versions/12" "$d/log"
check "an index with a tagged manifest: it keeps the tagged one" bash -c "! grep -qx 'delete /orgs/kairos-io/packages/container/sengu/versions/13' '$d/log'"

d=$(index_fake shared)
printf '{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[{"digest":"%s"},{"digest":"%s"}]}\n' \
    "$c1" "$c3" >"$d/raw-${new#sha256:}"
publish "$d" main-6-20261210-3f01840
check "a manifest the new index also lists: it is kept" bash -c "! grep -qx 'delete /orgs/kairos-io/packages/container/sengu/versions/12' '$d/log'"
check "a manifest the new index also lists: the other one goes" grep -qx "delete /orgs/kairos-io/packages/container/sengu/versions/13" "$d/log"

d=$(index_fake indextagged)
printf '[{"id":11,"name":"%s","metadata":{"container":{"tags":["v0.4.0-sway"]}}},{"id":12,"name":"%s","metadata":{"container":{"tags":[]}}},{"id":13,"name":"%s","metadata":{"container":{"tags":[]}}},{"id":22,"name":"%s","metadata":{"container":{"tags":["sway-main"]}}}]\n' \
    "$old" "$c1" "$c2" "$new" >"$d/versions.json"
publish "$d" main-6-20261210-3f01840
check "an index that keeps a tag: nothing deleted" bash -c "! grep -q '^delete' '$d/log'"

d=$(index_fake indexdelfail)
: >"$d/delete-fails"
publish "$d" main-6-20261210-3f01840
check "an index whose delete fails: exit 0 with a warning" \
    bash -c "test \"\$(cat '$d/rc')\" = 0 && grep -q '^::warning::' '$d/out'"
check "an index whose delete fails: one delete tried, its manifests kept" \
    test "$(grep -c '^::warning::' "$d/out")" = 1

d=$(index_fake rawfails)
: >"$d/raw-fails"
publish "$d" main-6-20261210-3f01840
check "an unreadable manifest: exit 0" test "$(rc "$d")" = 0
check "an unreadable manifest: a ::warning::" grep -q '^::warning::' "$d/out"
check "an unreadable manifest: only the index is deleted" \
    test "$(grep '^delete' "$d/log" | tr '\n' ' ')" = "delete /orgs/kairos-io/packages/container/sengu/versions/11 "

d=$(fake plain main-5-20261209-1111111)
printf '{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":"%s"},"layers":[{"digest":"%s"}]}\n' \
    "$c1" "$c2" >"$d/raw-${old#sha256:}"
publish "$d" main-6-20261210-3f01840
check "a plain image: it deletes it alone" \
    test "$(grep '^delete' "$d/log" | tr '\n' ' ')" = "delete /orgs/kairos-io/packages/container/sengu/versions/11 "

d=$(fake noversion main-5-20261209-1111111)
echo '[]' >"$d/versions.json"
publish "$d" main-6-20261210-3f01840
check "old digest not in the package list: exit 0 with a warning" \
    bash -c "test \"\$(cat '$d/rc')\" = 0 && grep -q '^::warning::' '$d/out'"

d=$(fake notastamp v0.4.0)
publish "$d" main-6-20261210-3f01840
check "a current tag without a stamp: it fails" test "$(rc "$d")" = 1
check "a current tag without a stamp: an ::error:: with the tag, digest and label" \
    grep -qF "::error::$repo:sway-main ($old) has the version label 'v0.4.0'" "$d/out"
check "a current tag without a stamp: no push" bash -c "! grep -q '^push' '$d/log'"
check "a current tag without a stamp: no delete" bash -c "! grep -q '^delete' '$d/log'"

d=$(fake nolabel)
echo "$old" >"$d/current"
publish "$d" main-6-20261210-3f01840
check "a current tag without a label: it fails" test "$(rc "$d")" = 1
check "a current tag without a label: an ::error:: naming the empty label" \
    grep -qF "::error::$repo:sway-main ($old) has the version label ''" "$d/out"
check "a current tag without a label: no push" bash -c "! grep -q '^push' '$d/log'"

d=$(fake nolabelindex)
echo "$old" >"$d/current"
: >"$d/image-index"
publish "$d" main-6-20261210-3f01840
check "an index without a label: it fails, no push" \
    bash -c "test \"\$(cat '$d/rc')\" = 1 && ! grep -q '^push' '$d/log'"

# .Image of an index is a map of platform to config: the label is read from
# linux/amd64's, so the guard still works.
d=$(fake idxolder main-7-20261211-2222222)
: >"$d/image-index"
publish "$d" main-6-20261210-3f01840
check "an index, main-7 then main-6: says skip" grep -q 'skip: main-7-20261211-2222222 is newer' "$d/out"
check "an index, main-7 then main-6: no push" bash -c "! grep -q '^push' '$d/log'"
d=$(fake idxnewer main-5-20261209-1111111)
: >"$d/image-index"
publish "$d" main-6-20261210-3f01840
check "an index, main-5 to main-6: it pushes" grep -qx "push $repo:sway-main" "$d/log"

d=$(fake broken)
: >"$d/inspect-fails"
publish "$d" main-6-20261210-3f01840
check "a registry error reading the tag: it fails" test "$(rc "$d")" != 0
check "a registry error reading the tag: no push" bash -c "! grep -q '^push' '$d/log'"

for s in main-6 main-06-20261210-3f01840 main-6-2026121-3f01840 main-6-20261210-3f0184 \
         main-6-20261210-3F01840 v1.2.3 ""; do
    d=$(fake "bad$RANDOM")
    publish "$d" "$s"
    check "malformed STAMP '$s': exit 2" test "$(rc "$d")" = 2
    check "malformed STAMP '$s': the usage message" grep -q '^usage: ' "$d/out"
    check "malformed STAMP '$s': no push" bash -c "! grep -q '^push' '$d/log'"
done
d=$(fake badflavor)
DRY_RUN=1 PUBLISH_MAIN_FAKE_DIR="$d" bash "$script" "$repo" sway-vm sway-desktop:dev main-6-20261210-3f01840 >"$d/out" 2>&1 && rc=0 || rc=$?
check "an unknown flavor: exit 2" test "$rc" = 2

# ---- the stamp parsers agree with pkg/isorelease's ----
gore="$(sed -n 's/^var mainStamp = regexp.MustCompile(`\(.*\)`)$/\1/p' pkg/isorelease/release.go)"
check "pkg/isorelease's stamp regexp is found" test -n "$gore"
kairos_arg() { # kairos_arg VERSION -> the KAIROS_VERSION build arg of `make image`, or nothing
    env -u KAIROS_VERSION make -n -s DESKTOP=sway VERSION="$1" image 2>/dev/null \
        | grep -o -- '--build-arg KAIROS_VERSION=[^ ]*' || true
}
for s in main-1-20261210-3f01840 main-1234-20261210-abcdef0 main-6 main-06-20261210-3f01840 \
         main-0-20261210-3f01840 main-6-2026121-3f01840 main-6-20261210-3f018401 \
         main-6-20261210-3F01840 xmain-6-20261210-3f01840 main-6-20261210-3f01840x \
         v1.2.3 v0.0.0; do
    run="$(printf '%s\n' "$s" | sed -nE 's/^main-([0-9]+)-.*/\1/p')"
    if printf '%s\n' "$s" | grep -qE "$gore"; then
        want="--build-arg KAIROS_VERSION=v0.0.0-main.$run"
        check "Makefile: VERSION=$s gives $want" test "$(kairos_arg "$s")" = "$want"
        d=$(fake "ok$RANDOM")
        publish "$d" "$s"
        check "script: $s is a stamp" test "$(rc "$d")" = 0
    else
        check "Makefile: VERSION=$s gives no KAIROS_VERSION" test -z "$(kairos_arg "$s")"
        d=$(fake "no$RANDOM")
        publish "$d" "$s"
        check "script: $s is not a stamp" test "$(rc "$d")" = 2
    fi
done
# `env make` everywhere: the make that PATH finds first, as CI runs it.
check "Makefile: no VERSION gives no KAIROS_VERSION" \
    bash -c '! env -u KAIROS_VERSION -u VERSION make -n -s DESKTOP=sway image | grep -q KAIROS_VERSION'
check "Makefile: a stamp is still passed as VERSION" \
    has "$(env -u KAIROS_VERSION make -n -s DESKTOP=sway VERSION=main-6-20261210-3f01840 image)" '--build-arg VERSION=main-6-20261210-3f01840'
check "Makefile: a release tag is passed as VERSION" \
    has "$(env -u KAIROS_VERSION make -n -s DESKTOP=sway VERSION=v1.2.3 image)" '--build-arg VERSION=v1.2.3'

# ---- the workflow ----
# step_block NAME -> the lines of the image job's step NAME, up to the next step.
step_block() {
    awk -v n="      - name: $1" '$0 == n {p=1; print; next} p && /^      - name: /{exit} p' "$wf"
}
on_main="github.event_name == 'push' && github.ref == 'refs/heads/main'"
build_name='Build the ${{ matrix.desktop }} image'
stamp_cmd='stamp="main-${{ github.run_number }}-$(date -u +%Y%m%d)-${GITHUB_SHA::7}"'
stamp_step="$(step_block 'Stamp the main build')"
build_step="$(step_block "$build_name")"
check_step="$(step_block 'Check the main build stamp')"
pub_step="$(step_block 'Publish the main build as <flavor>-main')"
check "the stamp step exists" test -n "$stamp_step"
check "the stamp step runs only on a push to main" has "$stamp_step" "if: $on_main"
check "the stamp is main-<run>-<UTC date>-<sha7>" has "$stamp_step" "$stamp_cmd"
check "the build passes the stamp as VERSION" has "$build_step" 'args+=("VERSION=$MAIN_STAMP")'
check "the build takes the stamp step's output" has "$build_step" 'MAIN_STAMP: ${{ steps.stamp.outputs.version }}'
check "the stamp is not in GITHUB_ENV (print-stage-key reads VERSION)" \
    bash -c '! grep -q "VERSION=.*GITHUB_ENV" "$1"' _ "$wf"
check "the stamp is checked on the built image, on main" has "$check_step" "if: $on_main"
check "the stamp check reads the labels" has "$check_step" 'check_image_labels "$img" "$DESKTOP" "$GPU" "$MAIN_STAMP"'
check "the stamp check reads /etc/sengu/release" has "$check_step" '/etc/sengu/release'
check "the stamp check reads /etc/kairos-release" has "$check_step" '/etc/kairos-release'
check "the publish step exists" test -n "$pub_step"
check "the publish step needs success and a built image" \
    has "$pub_step" "if: success() && steps.prebuilt.outputs.skip != 'true'"
check "the publish step names push" has_re "$pub_step" "^        if: .*github.event_name == 'push'"
check "the publish step names refs/heads/main" has_re "$pub_step" "^        if: .*github.ref == 'refs/heads/main'"
check "the publish step runs scripts/publish-main.sh" has "$pub_step" 'scripts/publish-main.sh "$IMAGE_REPO" "$DESKTOP"'
last_check="$(grep -n '^      - name: Check' "$wf" | tail -n 1 | cut -d: -f1)"
pub_line="$(grep -n '^      - name: Publish the main build as <flavor>-main$' "$wf" | cut -d: -f1 || true)"
check "the publish step comes after the last Check step" test "${pub_line:-0}" -gt "${last_check:-999999}"
image_job="$(awk '/^  image:$/{p=1; print; next} p && /^  [a-z]/{exit} p' "$wf")"
check "the image job can write packages" has "$image_job" 'packages: write'
check "a push to main builds the full line only" \
    has "$(grep -A2 -F '"$EVENT" == push' "$wf")" 'lines=["full"]'

exit "$fail"
