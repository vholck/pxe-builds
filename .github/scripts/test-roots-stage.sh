#!/bin/sh
# Tests of roots-build/stage.sh and the library it shares with the roots-local
# image (roots-build/lib.sh): version directory, marker, <name>@current,
# leftovers, space check and records. The script runs on a temporary
# directory: its fixed paths (/out, /record.sh, /build-info/build.json) are
# rewritten to it, and the releases are a small fixture served as file:// URLs.
# Runs as any user (owner: the current user). Needs curl, zstd, GNU tar, jq.
# Run from anywhere: sh .github/scripts/test-roots-stage.sh

set -u
here=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failed=0
fail() { echo "FAIL: $*" >&2; failed=$((failed + 1)); }

# the scripts, rewritten to $tmp
mkdir -p "$tmp/bin" "$tmp/out" "$tmp/rel" "$tmp/tmp"
for f in stage.sh lib.sh; do
    sed -e "s|^OUT=/out\$|OUT=$tmp/out|" -e "s|/record\.sh|$here/build-info/record.sh|g" \
        -e "s|/build-info/build\.json|$tmp/build.json|g" "$here/roots-build/$f" > "$tmp/bin/$f"
done
printf '%s\n' '{"format":1,"image":"roots-stage","built_by":{"repository":"unknown","commit":"unknown","run":"by hand"},"components":[]}' > "$tmp/build.json"

# release NAME TAG [KIND]: a release as build-roots.yml publishes it.
# KIND: badsum (wrong .sha256), huge (.info asks for more space than any disk
# has), novmlinuz (root without boot/netboot/vmlinuz)
release() {
    r=$tmp/src/$1-$2; d=$tmp/rel/root-$1-$2
    mkdir -p "$r/boot/netboot" "$r/etc" "$d"
    echo "kernel $1 $2" > "$r/boot/netboot/vmlinuz"
    echo "$2" > "$r/etc/version"; chmod 600 "$r/etc/version"
    ln -s ../boot/netboot/vmlinuz "$r/etc/link"
    [ "${3:-}" != novmlinuz ] || rm "$r/boot/netboot/vmlinuz"
    tar --numeric-owner -C "$r" -cf - . | zstd -q -o "$d/$1-$2.tar.zst"
    (cd "$d" && sha256sum "$1-$2.tar.zst" > "$1-$2.tar.zst.sha256")
    [ "${3:-}" != badsum ] || echo "$(printf '0%.0s' $(seq 64))  $1-$2.tar.zst" > "$d/$1-$2.tar.zst.sha256"
    unpacked=4096
    [ "${3:-}" != huge ] || unpacked=1000000000000000000
    printf 'NAME=%s\nTAG=%s\nARCHIVE_BYTES=%s\nUNPACKED_BYTES=%s\n' "$1" "$2" "$(wc -c < "$d/$1-$2.tar.zst")" "$unpacked" > "$d/$1-$2.info"
}
release r 1
release r 2
release r 3
release r bad badsum
release r huge huge
release r nok novmlinuz
release s 1

# stage.sh needs "set -o pipefail": busybox ash (the image) and bash have it,
# dash before 0.5.13 does not
shell="sh"
! command -v bash >/dev/null 2>&1 || shell="bash"

# stage EXPECTED-STATUS NAME TAG [ACTIVATE]: one start of the stage script
n=0
stage() {
    n=$((n + 1))
    ROOT_NAME=$2 ROOT_TAG=$3 ROOT_ACTIVATE=${4:-1} ROOT_URL_BASE="file://$tmp/rel" \
        PUID=$(id -u) PGID=$(id -g) TMPDIR=$tmp/tmp \
        "$shell" "$tmp/bin/stage.sh" > "$tmp/log.$n" 2>&1
    status=$?
    [ "$status" = "$1" ] || { cat "$tmp/log.$n" >&2; fail "start $n ($2 $3 ${4:-1}): exit $status, want $1"; }
}
ro=$tmp/out/ro
cur() { readlink "$ro/$1@current" 2>/dev/null || echo none; }
logged() { grep -qF "$2" "$tmp/log.$1" || fail "start $1: log lacks '$2'"; }

# not pinned: records only
stage 0 r ""
[ ! -e "$ro" ] || fail "not pinned: ro/ was made"
sh "$here/build-info/check.sh" "$tmp/out/build-info/roots-stage-r/build.json" "$tmp/out/build-info/roots-stage-r/settings.json" >/dev/null \
    || fail "not pinned: records do not fit the format"
[ "$(jq -r .image "$tmp/out/build-info/roots-stage-r/build.json")" = roots-stage-r ] || fail "build.json does not name roots-stage-r"

# first start: version, marker, @current
stage 0 r 1
[ -f "$ro/r@1/boot/netboot/vmlinuz" ] || fail "first start: no root"
[ "$(stat -c %a "$ro/r@1/etc/version")" = 600 ] || fail "first start: mode not kept"
[ "$(readlink "$ro/r@1/etc/link")" = ../boot/netboot/vmlinuz ] || fail "first start: symlink not kept"
grep -q "  r-1.tar.zst\$" "$ro/.r@1.complete" 2>/dev/null || fail "first start: no marker with the checksum"
[ "$(cur r)" = r@1 ] || fail "first start: @current is $(cur r)"
[ "$(jq -r '.settings[] | select(.name == "ROOT_TAG") | .effect' "$tmp/out/build-info/roots-stage-r/settings.json")" = "stages ro/r@1" ] \
    || fail "first start: settings.json does not say what is staged"

# second start: nothing changes
touch -d @0 "$ro/.r@1.complete"
stage 0 r 1
logged $n "r@1 is in place"
logged $n "r@current already points to r@1"
[ "$(stat -c %Y "$ro/.r@1.complete")" = 0 ] || fail "second start: marker rewritten"

# ROOT_ACTIVATE=0: staged, @current stays
stage 0 r 2 0
[ -f "$ro/.r@2.complete" ] || fail "ROOT_ACTIVATE=0: not staged"
[ "$(cur r)" = r@1 ] || fail "ROOT_ACTIVATE=0: @current moved to $(cur r)"

# a version directory without marker: fails, left alone
mkdir -p "$ro/r@3"; echo hand > "$ro/r@3/f"
stage 1 r 3
[ "$(cat "$ro/r@3/f")" = hand ] && [ ! -e "$ro/.r@3.complete" ] || fail "no marker: directory changed"
[ "$(cur r)" = r@1 ] || fail "no marker: @current moved"

# leftovers of this root are removed, those of another root are not
mkdir -p "$ro/r@9.partial/a" "$ro/s@1.partial"
ln -s r@1 "$ro/.r@current.4242"
stage 0 r 2
[ ! -e "$ro/r@9.partial" ] && [ ! -L "$ro/.r@current.4242" ] || fail "leftovers: not removed"
[ -d "$ro/s@1.partial" ] || fail "leftovers: another root's .partial was removed"
[ "$(cur r)" = r@2 ] || fail "leftovers: @current is $(cur r), want r@2"

# failures leave no .partial and @current as it was
stage 1 r bad
logged $n "sha256 mismatch"
stage 1 r huge
logged $n "not enough space in $ro"
stage 1 r nok
logged $n "has no boot/netboot/vmlinuz"
for t in bad huge nok; do
    [ ! -e "$ro/r@$t" ] && [ ! -e "$ro/r@$t.partial" ] && [ ! -e "$ro/.r@$t.complete" ] || fail "failed start $t left files"
done
[ "$(cur r)" = r@2 ] || fail "failed starts: @current moved"

# @current that is not a symlink is left alone
mkdir -p "$ro/s@current"
stage 1 s 1
[ -d "$ro/s@current" ] && [ ! -L "$ro/s@current" ] || fail "@current directory was replaced"

# bad names
stage 1 .r 1
stage 1 r a/b
stage 1 r 1 2

# back to the first version: no download, @current moves
stage 0 r 1
logged $n "r@current -> r@1"
sh "$here/build-info/check.sh" "$tmp/out/build-info/roots-stage-r/build.json" "$tmp/out/build-info/roots-stage-r/settings.json" >/dev/null \
    || fail "records do not fit the format"

if [ "$failed" -eq 0 ]; then
    echo "test-roots-stage.sh: all $n starts as expected"
else
    echo "test-roots-stage.sh: $failed failed" >&2
    exit 1
fi
