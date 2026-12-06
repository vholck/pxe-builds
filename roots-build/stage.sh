#!/bin/sh
# Runs each time the roots-stage image starts: puts one pinned version of a
# root file system (built by .github/workflows/build-roots.yml and published
# as a release asset) into the NFS server's read-only directory and points
# <name>@current at it.
#
# Environment:
#   ROOT_NAME      root to stage, e.g. debian-arm64 (required)
#   ROOT_TAG       version, e.g. 20261201-abc1234; empty: not pinned, nothing
#                  is done (exit 0)
#   ROOT_URL_BASE  default https://github.com/vholck/pxe-builds/releases/download
#   ROOT_ACTIVATE  1 (default): point <name>@current at this version;
#                  0: stage it only, @current stays (to test a version on
#                  ro/<name>@<tag> before machines get it)
#   PUID, PGID     owner of what this script creates outside the root itself
#                  (ro/, the @current link, marker files); default 500
# Mount: the NFS data directory (the one that holds ro/) at /out.
# Records: /out/build-info/roots-stage-<name>/build.json and settings.json.
#
# Result in /out/ro:
#   <name>@<tag>/              the root, never changed or deleted here
#   .<name>@<tag>.complete     marker: written after the root was verified
#                              and renamed into place (holds its sha256)
#   <name>@current -> <name>@<tag>   relative symlink, replaced atomically
# ro/<name> itself is never touched: the NFS server mounts the target of
# <name>@current there. Old versions are removed by the NFS server's tool,
# not here.
#
# Download: <base>/root-<name>-<tag>/<name>-<tag>.tar.zst, checked against
# <name>-<tag>.tar.zst.sha256 while it is unpacked (the archive is never
# stored), into <name>@<tag>.partial, renamed when the checksum matched.
set -eu
# busybox ash (the image) and bash have pipefail: a failed download fails the
# pipeline into tar
# shellcheck disable=SC3040
set -o pipefail

log() { echo "[roots-stage] $*"; }
die() { echo "[roots-stage] ERROR: $*" >&2; exit 1; }

NAME=${ROOT_NAME:-}
TAG=${ROOT_TAG:-}
BASE=${ROOT_URL_BASE:-https://github.com/vholck/pxe-builds/releases/download}
BASE=${BASE%/}
ACTIVATE=${ROOT_ACTIVATE:-1}
OUT=/out
RO=$OUT/ro
own() { chown -h "${PUID:-500}:${PGID:-500}" "$@"; }

[ -n "$NAME" ] || die "ROOT_NAME is not set"
case "$NAME" in *[!A-Za-z0-9._-]*|.*) die "ROOT_NAME '$NAME': only letters, digits, '.', '_' and '-'" ;; esac

# The records (README.md of the repository, "Build and settings records") in
# /out/build-info/roots-stage-<name>/: one container runs per root against
# the same directory, so each root has its own, and build.json carries that
# name too. In a subshell and guarded: never stops the staging ("set -e" does
# not apply in a function called with ||, hence the explicit exits).
REC=$OUT/build-info/roots-stage-$NAME
write_records() (
  # shellcheck source=build-info/record.sh
  . /record.sh || exit 1
  RECORD_OWNER="${PUID:-500}:${PGID:-500}"
  tmp=$(mktemp) || exit 1
  jq --arg image "roots-stage-$NAME" '.image = $image' /build-info/build.json > "$tmp" \
    && record_install_build "$tmp" "$REC"
  ok=$?
  rm -f "$tmp"
  [ "$ok" = 0 ] || exit 1
  record_begin "roots-stage-$NAME" || exit 1
  record_setting ROOT_NAME "$NAME" ""
  if [ -z "$TAG" ]; then
    record_setting ROOT_TAG "" "" "not pinned: nothing is staged"
    record_setting ROOT_ACTIVATE "$ACTIVATE" 1 "not used: not pinned"
  else
    record_setting ROOT_TAG "$TAG" "" "stages ro/$NAME@$TAG"
    if [ "$ACTIVATE" = 1 ]; then
      record_setting ROOT_ACTIVATE 1 1 "$NAME@current is pointed at $NAME@$TAG"
    else
      record_setting ROOT_ACTIVATE 0 1 "staged only: $NAME@current is left as it is"
    fi
  fi
  record_setting ROOT_URL_BASE "$BASE" https://github.com/vholck/pxe-builds/releases/download
  record_setting PUID "${PUID:-500}" 500
  record_setting PGID "${PGID:-500}" 500
  record_write_settings "$REC"
)

if [ -z "$TAG" ]; then
  if [ -d "$OUT" ]; then
    write_records || echo "[roots-stage] could not write the records in $REC" >&2
  fi
  log "$NAME: not pinned (ROOT_TAG empty), nothing to do"
  exit 0
fi
case "$TAG" in *[!A-Za-z0-9._-]*|.*) die "ROOT_TAG '$TAG': only letters, digits, '.', '_' and '-'" ;; esac
[ -d "$OUT" ] || die "$OUT is not mounted"
case "$ACTIVATE" in 0|1) ;; *) die "ROOT_ACTIVATE '$ACTIVATE': 0 or 1" ;; esac
write_records || echo "[roots-stage] could not write the records in $REC" >&2

VER=$NAME@$TAG
DIR=$RO/$VER
MARK=$RO/.$VER.complete
CUR=$RO/$NAME@current
FILE=$NAME-$TAG.tar.zst
URL=$BASE/root-$NAME-$TAG/$FILE

if [ ! -d "$RO" ]; then
  mkdir -p "$RO"; own "$RO"
fi

# Leftovers of an interrupted run for this root only (any version)
for p in "$RO/$NAME@"*.partial "$RO/.$NAME@current."*; do
  [ -e "$p" ] || [ -L "$p" ] || continue
  log "removing leftover $(basename "$p")"
  rm -rf "$p"
done

if [ -d "$DIR" ] && [ -f "$MARK" ]; then
  log "$VER is in place"
elif [ -e "$DIR" ]; then
  die "$DIR exists but was not completed by this stage image (no $(basename "$MARK")); it is left alone. Remove or rename it to stage $VER"
else
  log "$VER: fetching $URL"
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  curl -fsSL --retry 3 -o "$tmp/sha256" "$URL.sha256" || die "cannot download $URL.sha256"
  want=$(cut -d' ' -f1 < "$tmp/sha256")
  echo "$want" | grep -qx '[0-9a-f]\{64\}' || die "$URL.sha256 holds no sha256"

  # Space: at least twice the archive, and the unpacked size plus 10 % when
  # the release's .info gives it. Sizes from the .info; the archive's size
  # from the server when there is no .info.
  size=; unpacked=
  if curl -fsSL --retry 3 -o "$tmp/info" "$BASE/root-$NAME-$TAG/$NAME-$TAG.info" 2>/dev/null; then
    size=$(sed -n 's/^ARCHIVE_BYTES=\([0-9][0-9]*\)$/\1/p' "$tmp/info")
    unpacked=$(sed -n 's/^UNPACKED_BYTES=\([0-9][0-9]*\)$/\1/p' "$tmp/info")
  fi
  if [ -z "$size" ]; then
    size=$(curl -fsSIL "$URL" | tr -d '\r' | awk 'tolower($1)=="content-length:" {n=$2} END {print n+0}') || size=0
  fi
  [ "${size:-0}" -gt 0 ] || die "cannot learn the size of $URL; nothing changed"
  need=$((size * 2))
  if [ -n "$unpacked" ]; then
    u=$((unpacked + unpacked / 10))
    [ "$u" -le "$need" ] || need=$u
  fi
  free=$(( $(df -Pk "$RO" | awk 'NR==2 {print $4}') * 1024 ))
  [ "$free" -ge "$need" ] || die "not enough space in $RO: $((free / 1048576)) MiB free, $((need / 1048576)) MiB needed (archive $((size / 1048576)) MiB). Free space (old versions: the NFS server's tool) and restart"

  # Stream: one copy goes to sha256sum, the other is unpacked. Owners as
  # numbers, modes, special files and extended attributes (file
  # capabilities) as in the archive.
  mkdir "$DIR.partial"
  mkfifo "$tmp/fifo"
  sha256sum < "$tmp/fifo" > "$tmp/got" &
  sumpid=$!
  if ! curl -fsSL --retry 3 "$URL" | tee "$tmp/fifo" | zstd -dc \
      | tar -x -p --numeric-owner --xattrs --xattrs-include='*' -C "$DIR.partial" -f -; then
    wait "$sumpid" 2>/dev/null || true
    rm -rf "$DIR.partial"
    die "download or unpack of $URL failed; $(basename "$CUR") unchanged"
  fi
  wait "$sumpid" || { rm -rf "$DIR.partial"; die "checksum computation failed"; }
  got=$(cut -d' ' -f1 < "$tmp/got")
  if [ "$got" != "$want" ]; then
    rm -rf "$DIR.partial"
    die "sha256 mismatch for $FILE (got $got, want $want); $(basename "$CUR") unchanged"
  fi
  [ -f "$DIR.partial/boot/netboot/vmlinuz" ] || { rm -rf "$DIR.partial"; die "$FILE has no boot/netboot/vmlinuz"; }
  mv "$DIR.partial" "$DIR"
  echo "$want  $FILE" > "$MARK.tmp"; own "$MARK.tmp"; mv -f "$MARK.tmp" "$MARK"
  log "$VER unpacked ($(du -sh "$DIR" | cut -f1)), sha256 $want"
fi

if [ "$ACTIVATE" = 0 ]; then
  log "ROOT_ACTIVATE=0: $VER staged, $(basename "$CUR") left at $(readlink "$CUR" 2>/dev/null || echo nothing)"
  log "done"
  exit 0
fi

# Point <name>@current at this version: a new link under a temporary name,
# renamed over the old one (rename(2) replaces the link itself, never what it
# points to). "mv -T": without it mv would move the new link into the
# directory the old link points to. Busybox's mv renames with -T when the
# source resolves to a directory, which it does here; Dockerfile.stage checks
# this when the image is built.
if [ "$(readlink "$CUR" 2>/dev/null || true)" = "$VER" ]; then
  log "$(basename "$CUR") already points to $VER"
else
  if [ -e "$CUR" ] && [ ! -L "$CUR" ]; then
    die "$CUR exists and is not a symlink; left alone"
  fi
  t=$RO/.$NAME@current.$$
  ln -s "$VER" "$t"
  own "$t"
  mv -T -f "$t" "$CUR" || { rm -f "$t"; die "cannot replace $CUR"; }
  log "$(basename "$CUR") -> $VER"
fi
log "done"
