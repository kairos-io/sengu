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
#      old run number, so it cannot replace a newer build. When the tag
#      exists but its label is empty or not a main build stamp, the guard
#      cannot decide: it prints an ::error:: and exits 1 without pushing, so
#      a label it fails to read can never turn the guard off. (Remove such a
#      tag by hand to publish again.)
#   3. Tags LOCAL_IMAGE as IMAGE_REPO:<FLAVOR>-main and pushes it with
#      scripts/push-image.sh.
#   4. Deletes the GHCR package version of the replaced digest when it
#      differs from the new one and no tag is left on it. An image pushed
#      through the containerd store is an OCI index: GHCR lists each of its
#      manifests (the platform image, the attestation) as a package version of
#      its own and does not delete them with the index. So when the replaced
#      digest is an index (read before the push), each of its manifests that
#      has no tag and is not also in the new image is deleted after it. A
#      delete that fails or is refused is a ::warning::, never a failure: the
#      tag has moved.
#
# STAMP is a main build's stamp, main-<run>-<YYYYMMDD>-<sha7>, as
# pkg/isorelease's mainStamp parses it (test/update/check-publish-main.sh
# holds the two equal).
#
# DRY_RUN=1 with PUBLISH_MAIN_FAKE_DIR is the test seam: docker, gh and
# push-image become shell functions over files in that directory:
#   current         "<digest> <version label>" of the current tag; none: no tag;
#                   no label: the image has no version label
#   image-index     when present, .Image is an index's map keyed by platform
#   inspect-fails   when present, reading the tag fails with a registry error
#   new-digest      the digest the push returns; the push writes it to current
#   raw-<hex>       the raw manifest of sha256:<hex>; none: a plain image manifest
#   raw-fails       when present, reading a raw manifest fails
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
				if [ "${4:-}" = --raw ]; then
					if [ -e "$fake/raw-fails" ]; then
						echo "ERROR: failed to do request: Head \"https://ghcr.io/v2/\": EOF" >&2
						return 1
					fi
					local f="$fake/raw-${5##*@sha256:}"
					if [ -e "$f" ]; then
						cat "$f"
					else
						echo '{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json"}'
					fi
					return 0
				fi
				if [ -e "$fake/inspect-fails" ]; then
					echo "ERROR: failed to do request: Head \"https://ghcr.io/v2/\": EOF" >&2
					return 1
				fi
				if [ ! -s "$fake/current" ]; then
					echo "ERROR: $4: not found" >&2
					return 1
				fi
				local d v cfg
				read -r d v <"$fake/current"
				cfg='{"architecture":"amd64","os":"linux","config":{"Labels":{}}}'
				if [ -n "$v" ]; then
					cfg="$(printf '{"architecture":"amd64","os":"linux","config":{"Labels":{"%s":"%s"}}}' "$label" "$v")"
				fi
				case "$*" in
					*.Manifest*) printf '{"digest":"%s"}\n' "$d" ;;
					*.Image*)
						if [ -e "$fake/image-index" ]; then
							printf '{"linux/amd64":%s}\n' "$cfg"
						else
							printf '%s\n' "$cfg"
						fi
						;;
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

digest_re='^sha256:[0-9a-f]{64}$'

# children DIGEST -> the digests of the manifests DIGEST lists, one per line,
# when it is an index (or a Docker manifest list); nothing for an image
# manifest. Fails when the manifest cannot be read.
children() {
	local raw
	raw="$(docker buildx imagetools inspect --raw "$repo@$1")" || return 1
	jq -r 'if ((.mediaType // "") | test("image\\.index|manifest\\.list")) or ((.manifests // null) | type == "array")
		then (.manifests // [])[] | .digest // empty else empty end' <<<"$raw" |
		while read -r c; do
			if [[ "$c" =~ $digest_re ]]; then echo "$c"; fi
		done
}

# 1. The current tag. "not found" is no tag; any other error stops here, so a
# registry hiccup can never move the tag backwards.
current_digest="" current_version=""
for attempt in 1 2 3; do
	if out="$(docker buildx imagetools inspect "$ref" --format '{{json .Manifest}}' 2>&1)"; then
		current_digest="$(jq -r '.digest // empty' <<<"$out")"
		if ! cfg="$(docker buildx imagetools inspect "$ref" --format '{{json .Image}}')"; then
			echo "::error::$ref: cannot read the image config of $current_digest" >&2
			exit 1
		fi
		# One image gives its config itself; an index gives a map of platform
		# to config, of which this script publishes linux/amd64 only.
		current_version="$(jq -r --arg l "$label" '
			if type != "object" then {}
			elif has("config") then .
			elif has("linux/amd64") then .["linux/amd64"]
			else {} end
			| ((.config // {}).Labels // {})[$l] // "" | tostring' <<<"$cfg")"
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
if [[ -n "$current_digest" && ! "$current_digest" =~ $digest_re ]]; then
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
	# Fail closed: a label read wrong must not turn the guard off for good.
	echo "::error::$ref ($current_digest) has the version label '$current_version', not a main build stamp; not replacing it. Read: $(head -c 400 <<<"$cfg")"
	exit 1
fi

# The replaced image's manifests, read while the tag still names it.
old_children=""
if [ -n "$current_digest" ] && ! old_children="$(children "$current_digest")"; then
	echo "::warning::$ref: could not read the manifest of $current_digest; its child manifests will not be deleted"
	old_children=""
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

# 5. The replaced index's own manifests, which GHCR keeps as untagged
# versions. One that the new image also lists stays: it is still in use.
[ -n "$old_children" ] || exit 0
if ! new_children="$(children "$new_digest")"; then
	echo "::warning::$ref: could not read the manifest of $new_digest; the manifests of $current_digest are not deleted"
	exit 0
fi
for child in $old_children; do
	if grep -qxF -- "$child" <<<"$new_children"; then
		echo "$child is also in $new_digest; not deleting it"
		continue
	fi
	cv="$(jq -c --arg d "$child" 'map(select(.name == $d)) | first // empty' <<<"$list")"
	if [ -z "$cv" ]; then
		echo "::warning::$ref: $child of the replaced $current_digest is not in $versions; nothing deleted"
		continue
	fi
	ctags="$(jq -r '.metadata.container.tags // [] | join(" ")' <<<"$cv")"
	if [ -n "$ctags" ]; then
		echo "$child still has the tags $ctags; not deleting it"
		continue
	fi
	cid="$(jq -r .id <<<"$cv")"
	if ! gh api -X DELETE "$versions/$cid"; then
		echo "::warning::$ref: could not delete $child of the replaced $current_digest ($versions/$cid)"
		continue
	fi
	summary "deleted $child of the replaced $current_digest"
done
