#!/bin/sh
# Stage mode of the proxmox image (PROXMOX_MODE=stage): puts the Proxmox VE
# installer, prepared for network boot, where an HTTP server (Matchbox's
# assets directory, or any other) serves it.
#
# Environment:
#   PROXMOX_ISO           ISO file name, e.g. proxmox-ve_9.1-1.iso; empty:
#                         nothing is done (exit 0)
#   PROXMOX_ISO_SHA256    its sha256 (required with PROXMOX_ISO)
#   PROXMOX_ISO_URL_BASE  default https://download.proxmox.com/iso
#   PROXMOX_ANSWER_URL    where the installer fetches its answer file; default
#                         http://<PXE_LAN_IP>:<PROXMOX_ANSWER_PORT>/answer
#   PROXMOX_ANSWER_CERT_FINGERPRINT  sha256 fingerprint of the server's
#                         certificate, for an https answer URL with a
#                         self-signed certificate (optional)
#   PXE_LAN_IP, PROXMOX_ANSWER_PORT (default 8081): for the default URL
#   PUID, PGID            owner of the files written (default 500)
# Mount: the HTTP server's directory at /out.
#
# Result in /out/proxmox:
#   <name>/vmlinuz, <name>/initrd.img   the installer's kernel and initrd
#   <name>/proxmox.iso                  the ISO prepared by prepare-iso (answer
#                                       URL inside, /boot removed); iPXE hands
#                                       it to the kernel as /proxmox.iso
#   <name>/boot.ipxe                    the iPXE script prepare-iso wrote (its
#                                       ISO line edited to name proxmox.iso)
#   <name>/.complete                    marker: ISO checksum, answer URL
#   current -> <name>                   relative symlink, replaced atomically
# <name> is the ISO file name without ".iso". The answer URL is built into the
# initrd, so a changed URL prepares the version again. Other versions this
# script staged (they have a .complete marker) are deleted once current points
# to the new one; nothing else in /out/proxmox is touched.
# Records in /out/build-info/proxmox-stage: build.json and settings.json.
set -eu
# shellcheck disable=SC3040
set -o pipefail

log() { echo "[proxmox-stage] $*"; }
die() { echo "[proxmox-stage] ERROR: $*" >&2; exit 1; }
own() { chown -h "${PUID:-500}:${PGID:-500}" "$@"; }

ISO=${PROXMOX_ISO:-}
SUM=${PROXMOX_ISO_SHA256:-}
BASE=${PROXMOX_ISO_URL_BASE:-https://download.proxmox.com/iso}
BASE=${BASE%/}
PORT=${PROXMOX_ANSWER_PORT:-8081}
URL=${PROXMOX_ANSWER_URL:-}
FP=${PROXMOX_ANSWER_CERT_FINGERPRINT:-}
OUT=/out
P=$OUT/proxmox

# build-info/proxmox-stage/ in /out: what this image was built from
# (build.json) and the settings of this run (settings.json), for monitoring
# and web pages. Written after the checks, before the download, and also when
# nothing is pinned. In a subshell and guarded: a failure never stops the
# stage.
write_records() (
  # shellcheck source=build-info/record.sh
  . /record.sh
  RECORD_OWNER="${PUID:-500}:${PGID:-500}"
  record_begin proxmox-stage
  record_install_build /build-info/proxmox-stage/build.json "$OUT/build-info/proxmox-stage"
  if [ -n "$ISO" ]; then
    record_setting PROXMOX_ISO "$ISO" ""
  else
    record_setting PROXMOX_ISO "" "" "nothing is staged"
  fi
  record_setting PROXMOX_ISO_SHA256 "$SUM" ""
  record_setting PROXMOX_ISO_URL_BASE "$BASE" https://download.proxmox.com/iso
  # URL is the address the installer asks, after the default was applied
  if [ -n "${PROXMOX_ANSWER_URL:-}" ]; then
    record_setting PROXMOX_ANSWER_URL "$PROXMOX_ANSWER_URL" "" "the installer asks this URL"
    record_setting PXE_LAN_IP "${PXE_LAN_IP:-}" "" "not used: PROXMOX_ANSWER_URL is set"
    record_setting PROXMOX_ANSWER_PORT "$PORT" 8081 "not used: PROXMOX_ANSWER_URL is set"
  elif [ -n "$URL" ]; then
    record_setting PROXMOX_ANSWER_URL "" "" "not set: the installer asks $URL"
    record_setting PXE_LAN_IP "${PXE_LAN_IP:-}" ""
    record_setting PROXMOX_ANSWER_PORT "$PORT" 8081
  else
    # Nothing is pinned: the default URL was not worked out
    record_setting PROXMOX_ANSWER_URL "" ""
    record_setting PXE_LAN_IP "${PXE_LAN_IP:-}" ""
    record_setting PROXMOX_ANSWER_PORT "$PORT" 8081
  fi
  record_setting PROXMOX_ANSWER_CERT_FINGERPRINT "$FP" ""
  record_setting PUID "${PUID:-500}" 500
  record_setting PGID "${PGID:-500}" 500
  record_write_settings "$OUT/build-info/proxmox-stage"
)

if [ -z "$ISO" ]; then
  write_records || echo "[proxmox-stage] could not write the records in $OUT/build-info/proxmox-stage" >&2
  log "PROXMOX_ISO is empty: nothing to stage"
  exit 0
fi
case "$ISO" in *[!A-Za-z0-9._+-]*|.*) die "PROXMOX_ISO '$ISO': only a file name (letters, digits, '.', '_', '+', '-')" ;; esac
case "$ISO" in *.iso) ;; *) die "PROXMOX_ISO '$ISO' does not end in .iso" ;; esac
echo "$SUM" | grep -qx '[0-9a-f]\{64\}' || die "PROXMOX_ISO_SHA256 must be the ISO's sha256 (64 hex digits)"
if [ -z "$URL" ]; then
  [ -n "${PXE_LAN_IP:-}" ] || die "set PROXMOX_ANSWER_URL, or PXE_LAN_IP for the default http://<PXE_LAN_IP>:$PORT/answer"
  URL=http://$PXE_LAN_IP:$PORT/answer
fi
case "$URL" in http://*|https://*) ;; *) die "PROXMOX_ANSWER_URL '$URL' is not an http(s) URL" ;; esac
[ -d "$OUT" ] || die "$OUT is not mounted"
write_records || echo "[proxmox-stage] could not write the records in $OUT/build-info/proxmox-stage" >&2

NAME=${ISO%.iso}
DIR=$P/$NAME
MARK=$DIR/.complete
CUR=$P/current
WANT="sha256=$SUM url=$URL fingerprint=$FP"

if [ ! -d "$P" ]; then
  mkdir -p "$P"; own "$P"
fi
for p in "$P"/.*.partial "$P"/.current.*; do
  [ -e "$p" ] || [ -L "$p" ] || continue
  log "removing leftover $(basename "$p")"
  rm -rf "$p"
done

if [ -f "$MARK" ] && [ "$(cat "$MARK")" = "$WANT" ]; then
  log "$NAME is in place for $URL"
else
  [ ! -e "$DIR" ] || [ -f "$MARK" ] || die "$DIR exists but was not made by this stage (no .complete); left alone"
  # Space: the ISO and the prepared copy (about the same size) side by side,
  # plus 10 %
  size=$(curl -fsSIL "$BASE/$ISO" | tr -d '\r' | awk 'tolower($1)=="content-length:" {n=$2} END {print n+0}') || size=0
  [ "${size:-0}" -gt 0 ] || die "cannot reach $BASE/$ISO; nothing changed"
  need=$((size * 2 + size / 10))
  free=$(( $(df -Pk "$P" | awk 'NR==2 {print $4}') * 1024 ))
  [ "$free" -ge "$need" ] || die "not enough space in $P: $((free / 1048576)) MiB free, $((need / 1048576)) MiB needed"

  T=$P/.$NAME.partial
  mkdir -p "$T/out"
  log "downloading $BASE/$ISO ($((size / 1048576)) MiB)"
  curl -fsSL --retry 3 -o "$T/$ISO" "$BASE/$ISO" || { rm -rf "$T"; die "download of $BASE/$ISO failed"; }
  got=$(sha256sum "$T/$ISO" | cut -d' ' -f1)
  [ "$got" = "$SUM" ] || { rm -rf "$T"; die "sha256 mismatch for $ISO (got $got, want $SUM)"; }
  log "sha256 ok; preparing for network boot with answer URL $URL"
  set -- --fetch-from http --url "$URL" --pxe --pxe-loader ipxe --output "$T/out"
  [ -z "$FP" ] || set -- "$@" --cert-fingerprint "$FP"
  proxmox-auto-install-assistant prepare-iso "$T/$ISO" "$@" || { rm -rf "$T"; die "prepare-iso failed"; }
  rm -f "$T/$ISO"
  # The prepared ISO under a fixed name, whatever prepare-iso calls it
  # (<name>-auto-from-http-url[-fp].iso)
  set -- "$T/out"/*.iso
  [ $# = 1 ] && [ -s "$1" ] || { ls -l "$T/out" >&2; rm -rf "$T"; die "prepare-iso did not write one ISO"; }
  piso=$(basename "$1")
  mv "$1" "$T/out/proxmox.iso"
  for f in vmlinuz initrd.img boot.ipxe; do
    [ -s "$T/out/$f" ] || { ls -l "$T/out" >&2; rm -rf "$T"; die "prepare-iso wrote no $f"; }
  done
  sed -i "s|^initrd $piso |initrd proxmox.iso |" "$T/out/boot.ipxe"
  echo "$WANT" > "$T/out/.complete"
  chown -R "${PUID:-500}:${PGID:-500}" "$T/out"
  chmod -R a+rX "$T/out"
  rm -rf "$DIR"
  mv "$T/out" "$DIR"
  rm -rf "$T"
  log "$NAME staged: $(ls -s "$DIR" | tr '\n' ' ')"
fi

if [ "$(readlink "$CUR" 2>/dev/null || true)" = "$NAME" ]; then
  log "current already points to $NAME"
else
  if [ -e "$CUR" ] && [ ! -L "$CUR" ]; then die "$CUR exists and is not a symlink; left alone"; fi
  t=$P/.current.$$
  ln -s "$NAME" "$t"; own "$t"
  mv -T -f "$t" "$CUR" || { rm -f "$t"; die "cannot replace $CUR"; }
  log "current -> $NAME"
fi

# Older versions staged here
for d in "$P"/*/; do
  d=${d%/}
  [ ! -L "$d" ] && [ "$(basename "$d")" != "$NAME" ] && [ -f "$d/.complete" ] || continue
  log "removing old version $(basename "$d")"
  rm -rf "$d"
done
log "done"
