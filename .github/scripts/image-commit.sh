#!/usr/bin/env bash
# image-commit.sh [--label-only] IMAGE TAG
# Prints the commit the image IMAGE:TAG was built from, when the registry can
# show it without a pull: the image's label org.opencontainers.image.revision
# (the build workflows set it), and only when the tag of that name,
# IMAGE:<commit>, is the very same image. Prints nothing and returns 1 when
# the image has no such label, its platforms disagree, or the commit tag is
# missing or another image. With --label-only the commit tag is not looked at:
# for an image that is not tagged by commit (coreos, tagged by content).
# Needs docker buildx and jq; reads the registry only.
set -euo pipefail

label_only=false
if [ "$1" = --label-only ]; then label_only=true; shift; fi
image=$1
tag=$2

# imagetools prints one image config for a single-platform image and one per
# platform for an index: take the label wherever it is
commit=$(docker buildx imagetools inspect "${image}:${tag}" --format '{{json .Image}}' 2>/dev/null |
    jq -r '[.. | objects | .Labels? | objects | .["org.opencontainers.image.revision"] // empty]
           | unique | if length == 1 then .[0] else empty end') || exit 1
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || exit 1
if [ "$label_only" = true ]; then printf '%s\n' "$commit"; exit 0; fi

digest() {
    docker buildx imagetools inspect "$1" --format '{{json .Manifest}}' 2>/dev/null | jq -er '.digest'
}
by_tag=$(digest "${image}:${tag}") || exit 1
by_commit=$(digest "${image}:${commit}") || exit 1
[ "$by_tag" = "$by_commit" ] || exit 1
printf '%s\n' "$commit"
