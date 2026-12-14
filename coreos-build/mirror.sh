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
# sha256 in Fedora's meta.json of the release, and its detached signature
# (<file>.sig beside it) with gpgv against the Fedora signing keys built into
# the image ($KEYRING; build.env pins them). All three files of an
# architecture are checked before any of them is put in place: a bad
# signature, a signature by a key the keyring lacks, or a sha256 mismatch
# means no copy of that release for that architecture (what was fetched for it
# is deleted), and its machines load the release from Fedora.
# In /mirror/fedora-coreos:
#   fedora-coreos-<version>-live-{kernel,initramfs,rootfs}...   Fedora's names
#   .mirror-<arch>     marker: "<version> signatures-checked", then a line
#                      "<file> <bytes>" for each file kept for it. A marker
#                      with the version alone (written before signatures were
#                      checked) makes the next run check the files'
#                      signatures once.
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
KEYRING=/usr/share/coreos-mirror/fedora-signing-keys.gpg
# after the version in the first line of a marker whose files' signatures were checked
CHECKED=signatures-checked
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

# check_sig FILE SIG NAME: returns 0 when SIG is a good signature over FILE by
# a key in $KEYRING. Otherwise logs which case it is (bad signature, unknown
# key, expired or revoked key, not checkable) and returns 1.
check_sig() {
  if [ ! -s "$KEYRING" ]; then
    log "$a: $3: signature not checked: the keyring $KEYRING is missing from the image"
    return 1
  fi
  rc=0
  st=$(gpgv --status-fd 1 --keyring "$KEYRING" "$2" "$1" 2>/tmp/gpgv.err) || rc=$?
  good=$(status_arg GOODSIG)
  valid=$(status_arg VALIDSIG)
  if [ "$rc" = 0 ] && [ -n "$good" ] && [ -n "$valid" ]; then
    log "$a: $3: signature ok (key $valid)"
    return 0
  fi
  if [ -n "$(status_arg NO_PUBKEY)" ]; then
    log "$a: $3: UNKNOWN KEY: signed with key $(status_arg NO_PUBKEY), which is not among the Fedora signing keys of this image; an image with a newer keyring pin is needed"
  elif [ -n "$(status_arg BADSIG)" ]; then
    log "$a: $3: BAD SIGNATURE: the file does not match its signature by key $(status_arg BADSIG)"
  elif [ -n "$(status_arg EXPKEYSIG)$(status_arg REVKEYSIG)" ]; then
    log "$a: $3: REJECTED: signed with an expired or revoked key $(status_arg EXPKEYSIG)$(status_arg REVKEYSIG)"
  else
    log "$a: $3: signature could not be checked (gpgv exit $rc): $(tr '\n' ' ' < /tmp/gpgv.err)"
  fi
  return 1
}

# status_arg KEYWORD: the first argument (key id or fingerprint) of gpgv's
# status line KEYWORD in $st; empty when there is none.
status_arg() {
  echo "$st" | awk -v k="$1" '$1 == "[GNUPG:]" && $2 == k { print $3; exit }'
}

# discard: deletes what this run fetched for the architecture ($parts).
discard() {
  for p in $parts; do rm -f "$p"; done
  parts=
}

# Puts the three files of $VERSION for architecture $1 in place. Returns
# non-zero, with everything that was there left as it was and nothing that it
# fetched left behind, when it cannot.
mirror_arch() {
  a=$1
  mark=$D/.mirror-$a
  parts=
  ready=
  if [ -f "$mark" ] && [ "$(sed -n 1p "$mark")" = "$VERSION $CHECKED" ]; then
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
  echo "$VERSION $CHECKED" > "$new"
  # Each file is fetched under a temporary name and checked (sha256, then
  # signature); the new files are put in place only when all three pass
  for k in live-kernel live-initramfs live-rootfs; do
    n=$(echo "$meta" | jq -r --arg k "$k" '.images[$k].path // empty')
    sum=$(echo "$meta" | jq -r --arg k "$k" '.images[$k].sha256 // empty')
    size=$(echo "$meta" | jq -r --arg k "$k" '.images[$k].size // 0')
    case "$n" in ''|*/*|.*|*[!A-Za-z0-9._-]*) discard; log "$a: meta.json names no usable $k file ('$n')"; return 1 ;; esac
    echo "$sum" | grep -qx '[0-9a-f]\{64\}' || { discard; log "$a: meta.json has no sha256 for $n"; return 1; }
    echo "$n $size" >> "$new"
    f=$D/$n
    if [ -f "$f" ] && [ "$(sha256sum "$f" | cut -d' ' -f1)" = "$sum" ]; then
      # in place already (under a marker without signature check), or put
      # there by hand: kept when it is the same file and its signature is good
      log "$a: $n is there, sha256 ok"
      src=$f
    else
      if [ -f "$f" ]; then
        if [ -f "$mark" ] && sed 1d "$mark" | cut -d' ' -f1 | grep -qxF "$n"; then
          log "$a: $n is damaged; fetching it again"
        else
          discard
          log "$a: $n exists with another content and was not put there by this image; left alone"
          return 1
        fi
      fi
      free=$(( $(df -Pk "$D" | awk 'NR==2 {print $4}') * 1024 ))
      need=$((size + size / 10))
      [ "$free" -ge "$need" ] || { discard; log "$a: not enough space in $D for $n: $((free / 1048576)) MiB free, $((need / 1048576)) MiB needed"; return 1; }
      log "$a: downloading $n ($((size / 1048576)) MiB)"
      src=$D/.$n.partial
      parts="$parts $src"
      curl -fsSL --retry 3 -o "$src" "$SRC/$VERSION/$a/$n" || { discard; log "$a: download of $n failed"; return 1; }
      got=$(sha256sum "$src" | cut -d' ' -f1)
      [ "$got" = "$sum" ] || { discard; log "$a: sha256 mismatch for $n (got $got, want $sum)"; return 1; }
      ready="$ready $n"
    fi
    sig=$D/.$n.sig.partial
    parts="$parts $sig"
    curl -fsSL --retry 3 -o "$sig" "$SRC/$VERSION/$a/$n.sig" || { discard; log "$a: download of $n.sig failed"; return 1; }
    check_sig "$src" "$sig" "$n" || { discard; log "$a: release $VERSION is not kept for $a: nothing of it was put in place"; return 1; }
    rm -f "$sig"
  done
  # all three passed: the new files go in place
  for n in $ready; do
    p=$D/.$n.partial
    own "$p"
    chmod 644 "$p"
    mv -f "$p" "$D/$n"
  done
  parts=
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
