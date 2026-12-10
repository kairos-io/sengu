#!/usr/bin/env bash
# publish-main.sh IMAGE_REPO FLAVOR LOCAL_IMAGE STAMP
#
# Publishes a checked build of main as IMAGE_REPO:<FLAVOR>-main, the tag the
# Main update channel follows (pkg/isorelease MainTagSuffix). desktop-images.yml
# runs it on a push to main, after every check of that flavor passed.
#
#   1. Reads the current <FLAVOR>-main: its digest and its
#      io.kairos.sengu.version label. No such tag is no current image.
#   2. When the current label's run is greater than STAMP's, the tag never
#      moves backwards: it prints "skip: <current> is newer" (also to the
#      step summary) and exits 0. A re-run of an old workflow run keeps its
#      old run number, so it cannot replace a newer build.
#   3. Tags LOCAL_IMAGE as IMAGE_REPO:<FLAVOR>-main and pushes it with
#      scripts/push-image.sh.
#   4. Deletes the GHCR package version of the replaced digest when it
#      differs from the new one and no tag is left on it. A delete that fails
#      or is refused is a ::warning::, never a failure: the tag has moved.
#
# STAMP is a main build's stamp, main-<run>-<YYYYMMDD>-<sha7>, as
# pkg/isorelease's mainStamp parses it (test/update/check-publish-main.sh
# holds the two equal).
#
# DRY_RUN=1 with PUBLISH_MAIN_FAKE_DIR is the test seam: docker, gh and
# push-image become shell functions over files in that directory:
#   current         "<digest> <version label>" of the current tag; none: no tag
#   inspect-fails   when present, reading the tag fails with a registry error
#   new-digest      the digest the push returns; the push writes it to current
#   versions.json   the package's versions, as the API lists them
#   delete-fails    when present, the delete fails
#   log             every tag, push and delete, one per line
set -euo pipefail

usage() {
	echo "usage: $0 IMAGE_REPO FLAVOR LOCAL_IMAGE STAMP" >&2
	echo "  FLAVOR is sway, i3, niri, cosmic or server; STAMP is main-<run>-<YYYYMMDD>-<sha7>" >&2
	exit 2
}
[ "$#" -eq 4 ] || usage
repo=$1 flavor=$2 local_image=$3 stamp=$4
case "$flavor" in
	sway | i3 | niri | cosmic | server) ;;
	*) usage ;;
esac
# The one stamp regexp of the shell side; keep it equal to pkg/isorelease's.
stamp_re='^main-([1-9][0-9]*)-[0-9]{8}-[0-9a-f]{7}$'
[[ "$stamp" =~ $stamp_re ]] || usage
new_run=${BASH_REMATCH[1]}
[[ "$repo" =~ ^ghcr\.io/([^/]+)/([^/:]+)$ ]] || usage
owner=${BASH_REMATCH[1]} package=${BASH_REMATCH[2]}

here="$(cd "$(dirname "$0")" && pwd)"
ref="$repo:$flavor-main"
label=io.kairos.sengu.version

if [ "${DRY_RUN:-}" = 1 ]; then
	fake=${PUBLISH_MAIN_FAKE_DIR:?DRY_RUN=1 needs PUBLISH_MAIN_FAKE_DIR}
	docker() {
		case "$1 ${2:-}" in
			"buildx imagetools")
				if [ -e "$fake/inspect-fails" ]; then
					echo "ERROR: failed to do request: Head \"https://ghcr.io/v2/\": EOF" >&2
					return 1
				fi
				if [ ! -s "$fake/current" ]; then
					echo "ERROR: $4: not found" >&2
					return 1
				fi
				local d v
				read -r d v <"$fake/current"
				case "$*" in
					*.Manifest*) printf '{"digest":"%s"}\n' "$d" ;;
					*.Image*) printf '{"config":{"Labels":{"%s":"%s"}}}\n' "$label" "$v" ;;
					*) return 1 ;;
				esac
				;;
			"tag "*) echo "tag $2 $3" >>"$fake/log" ;;
			*) echo "fake docker: $*" >&2; return 1 ;;
		esac
	}
	push_image() {
		echo "push $1" >>"$fake/log"
		local d
		d="$(cat "$fake/new-digest")"
		echo "$d $stamp" >"$fake/current"
		echo "$d"
	}
	gh() {
		case "$*" in
			"api -X DELETE "*)
				if [ -e "$fake/delete-fails" ]; then
					echo "gh: Package not found. (HTTP 404)" >&2
					return 1
				fi
				echo "delete $4" >>"$fake/log"
				;;
			"api --paginate "*) cat "$fake/versions.json" ;;
			*) echo "fake gh: $*" >&2; return 1 ;;
		esac
	}
else
	push_image() { "$here/push-image.sh" "$1"; }
fi

summary() { # summary LINE: to stdout and the step summary
	echo "$1"
	if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then echo "$1" >>"$GITHUB_STEP_SUMMARY"; fi
}

# 1. The current tag. "not found" is no tag; any other error stops here, so a
# registry hiccup can never move the tag backwards.
current_digest="" current_version=""
for attempt in 1 2 3; do
	if out="$(docker buildx imagetools inspect "$ref" --format '{{json .Manifest}}' 2>&1)"; then
		current_digest="$(jq -r '.digest // empty' <<<"$out")"
		cfg="$(docker buildx imagetools inspect "$ref" --format '{{json .Image}}')"
		# One image has its config at the top; an index maps each platform to one.
		current_version="$(jq -r --arg l "$label" \
			'[.. | objects | .Labels? // empty | objects | .[$l] // empty] | first // ""' <<<"$cfg")"
		break
	fi
	if grep -qiE 'not found|manifest unknown|name unknown' <<<"$out"; then
		break
	fi
	if [ "$attempt" = 3 ]; then
		echo "publish-main: cannot read $ref: $out" >&2
		exit 1
	fi
	sleep "${RETRY_DELAY:-10}"
done
if [[ -n "$current_digest" && ! "$current_digest" =~ ^sha256:[0-9a-f]{64}$ ]]; then
	echo "publish-main: $ref has a digest that is not one: '$current_digest'" >&2
	exit 1
fi

# 2. Never backwards.
if [ -z "$current_digest" ]; then
	echo "$ref does not exist yet"
elif [[ "$current_version" =~ $stamp_re ]]; then
	if ((BASH_REMATCH[1] > new_run)); then
		summary "skip: $current_version is newer"
		exit 0
	fi
	echo "$ref is $current_version ($current_digest)"
else
	echo "$ref is '$current_version', not a main build; replacing it"
fi

# 3. Push.
docker tag "$local_image" "$ref"
new_digest="$(push_image "$ref")"
summary "published $ref: $stamp ($new_digest)"

# 4. Delete the replaced image.
if [ -z "$current_digest" ] || [ "$current_digest" = "$new_digest" ]; then
	exit 0
fi
versions="/orgs/$owner/packages/container/$package/versions"
if ! list="$(gh api --paginate "$versions?per_page=100" | jq -s 'add // []')"; then
	echo "::warning::$ref: could not list $versions to delete the replaced $current_digest"
	exit 0
fi
version="$(jq -c --arg d "$current_digest" 'map(select(.name == $d)) | first // empty' <<<"$list")"
if [ -z "$version" ]; then
	echo "::warning::$ref: the replaced $current_digest is not in $versions; nothing deleted"
	exit 0
fi
tags="$(jq -r '.metadata.container.tags // [] | join(" ")' <<<"$version")"
if [ -n "$tags" ]; then
	echo "$current_digest still has the tags $tags; not deleting it"
	exit 0
fi
id="$(jq -r .id <<<"$version")"
if ! gh api -X DELETE "$versions/$id"; then
	echo "::warning::$ref: could not delete the replaced $current_digest ($versions/$id)"
	exit 0
fi
summary "deleted the replaced $current_digest"
