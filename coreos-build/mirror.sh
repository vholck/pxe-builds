#!/bin/sh
# Mirror mode of the coreos image (COREOS_MODE=mirror): keeps a copy of the
# newest stable release's live PXE files (kernel, initramfs, root file system;
# about 900 MB per architecture) where an HTTP server on the boot server
# serves them, and tells ipxe/fcos.ipxe about it. A machine then boots Fedora
# CoreOS without fetching anything from Fedora.
#
# A service of its own, so that the download never delays the files the stage
# mode publishes. Nothing should wait for it.
#
# Environment:
#   COREOS_MIRROR_ARCHES  architectures to keep, of "aarch64 x86_64"; empty:
#                         nothing is kept, and copies made earlier are removed
#   COREOS_MIRROR_URL     where iPXE and the live system find the directory
#                         fedora-coreos/ of the mount /mirror; iPXE expands
#                         it. Default (Matchbox's assets directory):
#                         http://${next-server}:8080/assets/fedora-coreos
#   PUID, PGID            owner of the files written (default 500)
# Mounts:
#   /out     the TFTP root (ipxe/coreos/mirror.ipxe, build-info/coreos-mirror/)
#   /mirror  the HTTP server's directory; the files go to /mirror/fedora-coreos/
#
# The release is the one this image boots by default
# (ipxe/coreos/fedora-coreos-stable.ipxe). Each file is checked against the
# sha256 in Fedora's meta.json of the release. In /mirror/fedora-coreos:
#   fedora-coreos-<version>-live-{kernel,initramfs,rootfs}...   Fedora's names
#   .mirror-<arch>     marker: the version, then a line "<file> <bytes>" for
#                      each file kept for it
# ipxe/coreos/mirror.ipxe names an architecture only once all three files are
# in place; until then, and for any other release, fcos.ipxe loads from Fedora.
# The previous release's files are removed after the new ones are in place.
# Only files a marker names are ever deleted.
set -eu

log() { echo "[coreos-mirror] $*"; }
die() { echo "[coreos-mirror] ERROR: $*" >&2; exit 1; }
own() { chown "${PUID:-500}:${PGID:-500}" "$@"; }

SRC=https://builds.coreos.fedoraproject.org/prod/streams/stable/builds
# shellcheck disable=SC2016  # ${next-server} is for iPXE to expand
DEFAULT_URL='http://${next-server}:8080/assets/fedora-coreos'
URL=${COREOS_MIRROR_URL:-$DEFAULT_URL}
URL=${URL%/}
ARCHES=$(echo "${COREOS_MIRROR_ARCHES:-}" | tr ',' ' ')
OUT=/out
D=/mirror/fedora-coreos
VERSION=$(sed -n 's/^set fcos_version //p' /assets/tftp/ipxe/coreos/fedora-coreos-stable.ipxe)

write_records() (
  # shellcheck source=build-info/record.sh
  . /record.sh
  RECORD_OWNER="${PUID:-500}:${PGID:-500}"
  record_begin coreos-mirror
  if [ -n "$ARCHES" ]; then
    record_setting COREOS_MIRROR_ARCHES "${COREOS_MIRROR_ARCHES:-}" "" "release $VERSION is kept"
  else
    record_setting COREOS_MIRROR_ARCHES "" "" "nothing is kept; machines load from Fedora"
  fi
  record_setting COREOS_MIRROR_URL "$URL" "$DEFAULT_URL"
  record_setting PUID "${PUID:-500}" 500
  record_setting PGID "${PGID:-500}" 500
  record_write_settings "$OUT/build-info/coreos-mirror"
)

# ipxe/coreos/mirror.ipxe: which architectures fcos.ipxe may load from here.
# $1: the architectures whose files are complete.
write_ipxe() {
  f=$OUT/ipxe/coreos/mirror.ipxe
  mkdir -p "$OUT/ipxe/coreos"
  {
    echo '#!ipxe'
    echo '# Written by the coreos image in mirror mode (coreos-build/mirror.sh):'
    echo '# the Fedora CoreOS release kept on this server, per architecture.'
    echo '# Read by ipxe/fcos.ipxe; any other release is loaded from Fedora.'
    if [ -n "$1" ]; then
      echo "set fcos_mirror_base $URL"
      for a in $1; do echo "set fcos_mirror_$a $VERSION"; done
    fi
  } > "$f.stage-tmp"
  own "$f.stage-tmp"
  mv -f "$f.stage-tmp" "$f"
}

# Removes the files marker $1 names, except those listed in file $2 (may be
# missing), then the marker itself when $2 is missing.
remove_marked() {
  [ -f "$1" ] || return 0
  sed 1d "$1" | while read -r n _; do
    case "$n" in ''|*/*|.*) continue ;; esac
    [ -f "$D/$n" ] || continue
    if [ -f "$2" ] && sed 1d "$2" | cut -d' ' -f1 | grep -qxF "$n"; then continue; fi
    rm -f "$D/$n"
    log "removed $n"
  done
  [ -f "$2" ] || rm -f "$1"
}

# Puts the three files of $VERSION for architecture $1 in place. Returns
# non-zero, with everything that was there left as it was, when it cannot.
mirror_arch() {
  a=$1
  mark=$D/.mirror-$a
  if [ -f "$mark" ] && [ "$(sed -n 1p "$mark")" = "$VERSION" ]; then
    # complete: three files, each with the size noted when it was checked
    ok=$(sed 1d "$mark" | while read -r n size; do
      [ -f "$D/$n" ] && [ "$(stat -c %s "$D/$n")" = "$size" ] && echo ok
    done | wc -l)
    if [ "$ok" = 3 ] && [ "$(sed 1d "$mark" | wc -l)" = 3 ]; then
      log "$a: $VERSION is in place"
      return 0
    fi
  fi
  meta=$(curl -fsSL --retry 3 "$SRC/$VERSION/$a/meta.json") || { log "$a: cannot read $SRC/$VERSION/$a/meta.json"; return 1; }
  new=/tmp/mirror-$a.new
  echo "$VERSION" > "$new"
  for k in live-kernel live-initramfs live-rootfs; do
    n=$(echo "$meta" | jq -r --arg k "$k" '.images[$k].path // empty')
    sum=$(echo "$meta" | jq -r --arg k "$k" '.images[$k].sha256 // empty')
    size=$(echo "$meta" | jq -r --arg k "$k" '.images[$k].size // 0')
    case "$n" in ''|*/*|.*|*[!A-Za-z0-9._-]*) log "$a: meta.json names no usable $k file ('$n')"; return 1 ;; esac
    echo "$sum" | grep -qx '[0-9a-f]\{64\}' || { log "$a: meta.json has no sha256 for $n"; return 1; }
    echo "$n $size" >> "$new"
    if [ -f "$D/$n" ]; then
      # there from an interrupted run, or put there by hand: use it when it is the same file
      if [ "$(sha256sum "$D/$n" | cut -d' ' -f1)" = "$sum" ]; then
        log "$a: $n is there, sha256 ok"
        continue
      fi
      if [ -f "$mark" ] && sed 1d "$mark" | cut -d' ' -f1 | grep -qxF "$n"; then
        log "$a: $n is damaged; fetching it again"
      else
        log "$a: $n exists with another content and was not put there by this image; left alone"
        return 1
      fi
    fi
    free=$(( $(df -Pk "$D" | awk 'NR==2 {print $4}') * 1024 ))
    need=$((size + size / 10))
    [ "$free" -ge "$need" ] || { log "$a: not enough space in $D for $n: $((free / 1048576)) MiB free, $((need / 1048576)) MiB needed"; return 1; }
    log "$a: downloading $n ($((size / 1048576)) MiB)"
    p=$D/.$n.partial
    curl -fsSL --retry 3 -o "$p" "$SRC/$VERSION/$a/$n" || { rm -f "$p"; log "$a: download of $n failed"; return 1; }
    got=$(sha256sum "$p" | cut -d' ' -f1)
    [ "$got" = "$sum" ] || { rm -f "$p"; log "$a: sha256 mismatch for $n (got $got, want $sum)"; return 1; }
    own "$p"
    chmod 644 "$p"
    mv -f "$p" "$D/$n"
  done
  # The new marker first names old and new files, so nothing is orphaned if
  # this stops between here and the removal of the old release
  if [ -f "$mark" ]; then cp "$mark" "/tmp/old-$a"; else : > "/tmp/old-$a"; fi
  { cat "$new"; sed 1d "/tmp/old-$a"; } | awk 'NR==1 || !seen[$1]++' > "$mark.tmp"
  own "$mark.tmp"; mv -f "$mark.tmp" "$mark"
  mv -f "$new" "/tmp/mirror-$a"
  log "$a: $VERSION is in place"
}

[ -n "$VERSION" ] || die "no release in /assets/tftp/ipxe/coreos/fedora-coreos-stable.ipxe"
[ -d "$OUT" ] || die "$OUT (the TFTP root) is not mounted"
for a in $ARCHES; do
  case "$a" in aarch64|x86_64) ;; *) die "COREOS_MIRROR_ARCHES: '$a' is not one of aarch64, x86_64" ;; esac
done
write_records || echo "[coreos-mirror] could not write the records in $OUT/build-info/coreos-mirror" >&2

if [ -z "$ARCHES" ] && [ ! -d "$D" ]; then
  write_ipxe ""
  log "COREOS_MIRROR_ARCHES is empty: nothing to keep"
  exit 0
fi
[ -d /mirror ] || die "/mirror (the HTTP server's directory) is not mounted"
if [ ! -d "$D" ]; then mkdir -p "$D"; own "$D"; fi
for p in "$D"/.*.partial "$D"/.mirror-*.tmp; do
  [ -e "$p" ] || continue
  log "removing leftover $(basename "$p")"
  rm -f "$p"
done

DONE=
FAILED=
for a in $ARCHES; do
  if mirror_arch "$a"; then DONE="$DONE $a"; else FAILED="$FAILED $a"; fi
done
DONE=${DONE# }
write_ipxe "$DONE"

# Now that fcos.ipxe no longer points at them: the previous release's files,
# and those of an architecture that is no longer kept
for a in $DONE; do
  # no list in /tmp: the release was in place already, nothing to remove
  [ -f "/tmp/mirror-$a" ] || continue
  remove_marked "$D/.mirror-$a" "/tmp/mirror-$a"
  cp "/tmp/mirror-$a" "$D/.mirror-$a.tmp"; own "$D/.mirror-$a.tmp"; mv -f "$D/.mirror-$a.tmp" "$D/.mirror-$a"
done
for mark in "$D"/.mirror-*; do
  [ -f "$mark" ] || continue
  a=${mark##*/.mirror-}
  case " $ARCHES " in *" $a "*) continue ;; esac
  log "$a is no longer kept"
  remove_marked "$mark" /nonexistent
done
if [ -z "$ARCHES" ]; then rmdir "$D" 2>/dev/null || true; fi

[ -z "$FAILED" ] || die "not in place:$FAILED (machines of that architecture load from Fedora); in place: ${DONE:-none}"
log "done: ${DONE:-nothing kept}, release $VERSION, served as $URL"
