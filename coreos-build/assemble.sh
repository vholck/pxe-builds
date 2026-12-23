#!/bin/bash
# Puts together the TFTP tree of the coreos-stage image.
#
#   assemble.sh <store-dir> <out-dir>
#
# 1. Finds the last $KEEP (default 6) Fedora CoreOS stable releases.
# 2. For each, takes the extra initrd (or the ".none" marker that says the
#    release needs none) from <store-dir>; builds it with the coreos-build image
#    ($BUILD_IMAGE, default coreos-build) when missing. CI fills and saves
#    <store-dir> from the GitHub release "coreos-extra-initrds", so each release
#    is built only once. The name in the store ends in a key, a hash of what
#    makes the archive besides the release (build-extra-initrd.sh, the
#    Dockerfile of its tools and that file's base image): a change to one of
#    them builds every release again. Files with another key are not used.
# 3. Writes <out-dir>/tftp: the fixed files from tftp/ next to this script,
#    the extra initrds under coreos/initrd/, the newest release in
#    ipxe/coreos/fedora-coreos-stable.ipxe, and build-info/coreos/ (build.json
#    with ../build-info/record.sh, which needs jq).
# 4. Prints "content=<hash>" of the tree, of the stage image's own files and
#    of its build settings (the image tag; same content, same tag).
#
# Build settings: those of Dockerfile.stage (the signing keys of the mirror
# mode) and of Dockerfile (its base image), from build.env in the environment:
# set -a; . ./build.env; set +a
set -euo pipefail

STORE=${1:?store dir}
OUT=${2:?out dir}
KEEP=${KEEP:-6}
BUILD_IMAGE=${BUILD_IMAGE:-coreos-build}
HERE=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=build-info/settings.sh
. "$HERE/../build-info/settings.sh"
require_settings COREOS_SIGNING_KEYS_COMMIT COREOS_SIGNING_KEYS_SHA256 IMAGE_FEDORA
mkdir -p "$STORE"
STORE=$(cd "$STORE" && pwd)

# Newest last in releases.json; keep releases that have an aarch64 build.
# Parsed with the build image's python3, so this script needs only docker
# (a Fedora CoreOS or Flatcar host has no python).
mapfile -t RELEASES < <(curl -fsSL --retry 3 https://builds.coreos.fedoraproject.org/prod/streams/stable/releases.json |
  docker run --rm -i --entrypoint python3 "$BUILD_IMAGE" -c '
import json, sys
rel = [r["version"] for r in json.load(sys.stdin)["releases"]
       if any(i.get("architecture") == "aarch64" for i in r.get("oci-images", []))]
print("\n".join(rel[-int(sys.argv[1]):]))' "$KEEP")
[ "${#RELEASES[@]}" -gt 0 ] || { echo "[assemble] no releases found" >&2; exit 1; }
NEWEST=${RELEASES[${#RELEASES[@]}-1]}
echo "[assemble] stable releases: ${RELEASES[*]}"

KEY=$( { (cd "$HERE" && sha256sum build-extra-initrd.sh Dockerfile)
         for name in $(settings_args "$HERE/Dockerfile" "$HERE/../build.env"); do printf '%s=%s\n' "$name" "$(printenv "$name")"; done; } \
  | sha256sum | cut -c1-12)
echo "[assemble] store key: $KEY"
# the key describes the script in this tree, so the image must hold the same one
[ "$(docker run --rm --entrypoint sha256sum "$BUILD_IMAGE" /build-extra-initrd.sh | cut -d' ' -f1)" = "$(sha256sum < "$HERE/build-extra-initrd.sh" | cut -d' ' -f1)" ] || {
  echo "[assemble] $BUILD_IMAGE was built from another build-extra-initrd.sh; build it again (coreos-build/README.md)" >&2; exit 1; }

for v in "${RELEASES[@]}"; do
  n=fedora-coreos-$v-aarch64
  if [ -f "$STORE/$n-$KEY.cpio" ] || [ -f "$STORE/$n-$KEY.none" ]; then
    echo "[assemble] $v: from the store"
    continue
  fi
  echo "[assemble] $v: building"
  # into an empty directory: the store may hold the release's file of another
  # key. As the calling user, so the files in the store are ours
  rm -rf "$STORE/new"
  mkdir "$STORE/new"
  docker run --rm --user "$(id -u):$(id -g)" -v "$STORE/new:/out" "$BUILD_IMAGE" fedora-coreos "$v" /out
  for ext in cpio none; do
    if [ -f "$STORE/new/$n.$ext" ]; then mv "$STORE/new/$n.$ext" "$STORE/$n-$KEY.$ext"; fi
  done
  rmdir "$STORE/new"
done

T=$OUT/tftp
rm -rf "$T"
mkdir -p "$T/coreos/initrd" "$T/ipxe/coreos" "$T/build-info/coreos"
cp -r "$HERE/tftp/." "$T/"
# build-info/coreos/build.json (README.md of the repository, "Build and
# settings records"): one component per release. No "for", because nothing
# here is per Pi model (the extra initrd serves every aarch64 machine). built_by comes from BUILT_BY_* in the environment (CI).
# shellcheck source=build-info/record.sh
. "$HERE/../build-info/record.sh"
record_begin coreos
: > "$T/build-info/coreos/releases"
for v in "${RELEASES[@]}"; do
  n=fedora-coreos-$v-aarch64
  record_component "Fedora CoreOS" source=https://fedoraproject.org/coreos/ version="$v"
  if [ -f "$STORE/$n-$KEY.cpio" ]; then
    # published without the key: fcos.ipxe asks for the release's name, and an
    # archive that came out the same must not make a new image
    cp "$STORE/$n-$KEY.cpio" "$T/coreos/initrd/$n.cpio"
    echo "$v extra-initrd" >> "$T/build-info/coreos/releases"
    record_option "extra initrd (aarch64)" "built: coreos/initrd/$n.cpio"
  else
    echo "$v none-needed" >> "$T/build-info/coreos/releases"
    record_option "extra initrd (aarch64)" "none needed"
  fi
done
# The keyring of the mirror mode (Dockerfile.stage fetches and checks it)
record_component "Fedora signing keys (mirror mode)" \
  source=https://github.com/coreos/coreos-installer/blob/main/src/signing-keys.asc commit="$COREOS_SIGNING_KEYS_COMMIT"
record_setting KEEP "$KEEP" 6 "the last $KEEP stable releases; $NEWEST boots when no fcos_version is set"
record_setting COREOS_SIGNING_KEYS_SHA256 "$COREOS_SIGNING_KEYS_SHA256" "$COREOS_SIGNING_KEYS_SHA256" "the keyring file must have this sha256"
record_write_build "$T/build-info/coreos"

cat > "$T/ipxe/coreos/fedora-coreos-stable.ipxe" <<EOF
#!ipxe
# Newest Fedora CoreOS stable release in this image (written by
# coreos-build/assemble.sh). Used by ipxe/fcos.ipxe when no
# fcos_version is set.
set fcos_version $NEWEST
EOF

# The tag hashes the published files, the files that make the stage image
# (a change to stage.sh must ship too) and its build settings (a new keyring
# pin must ship too). build.json is left out: it names the
# CI run, which differs every day, and would make a new tag daily for the
# same content.
(cd "$T" && find . -type f ! -path ./build-info/coreos/files.sha256 ! -path ./build-info/coreos/build.json \
  | LC_ALL=C sort | xargs sha256sum) > "$T/build-info/coreos/files.sha256"
CONTENT=$( { cat "$T/build-info/coreos/files.sha256"
             (cd "$HERE/.." && sha256sum coreos-build/stage.sh coreos-build/mirror.sh coreos-build/Dockerfile.stage build-info/record.sh build-info/settings.sh)
             for name in $(settings_args "$HERE/Dockerfile.stage" "$HERE/../build.env"); do printf '%s=%s\n' "$name" "$(printenv "$name")"; done; } \
  | sha256sum | cut -c1-16)
echo "[assemble] newest: $NEWEST; content $CONTENT"
echo "content=$CONTENT"
echo "newest=$NEWEST"
