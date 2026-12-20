#!/bin/sh
# Shared by the images that put a root file system into an NFS server's
# read-only directory: roots-stage (stage.sh: unpacks a root built in CI) and
# roots-local (local-run.sh: builds a root on the host from the
# distributor's download). Source this file; it runs nothing by itself. Plain
# sh (busybox ash and dash), needs jq for the records.
#
# The layout it keeps, in <data dir>/ro (README.md, "The @current contract"):
#   <name>@<version>/                 a root, never changed or deleted here
#   .<name>@<version>.complete        marker: written after the root was
#                                     complete and renamed into place
#   <name>@current -> <name>@<version>   relative symlink, replaced atomically
#   <name>@<version>.partial/         a root being made; removed as a
#                                     leftover at the next start
# ro/<name> itself is never touched.
#
# The caller sets, before it calls a function:
#   ROOTS_LOG     prefix of the log lines, e.g. roots-stage
#   ROOTS_MAKER   who completes a version, for the message about a version
#                 directory without marker, e.g. "this stage image"
#   ROOTS_ACTION  what the caller does to a version, e.g. "stage"
#   PUID, PGID    owner of what is made outside a root (default 500)
#
# Functions:
#   log TEXT, die TEXT                    log line; error line and exit 1
#   roots_own PATH...                     chown -h to PUID:PGID
#   roots_check_word WHAT VALUE           dies unless VALUE is letters,
#                                         digits, '.', '_', '-', not
#                                         starting with '.'
#   roots_records_begin IMAGE DIR         (in a subshell) copies the image's
#                                         build.json to DIR with "image" set
#                                         to IMAGE, and starts its settings
#                                         record (record.sh)
#   roots_prepare RO NAME                 makes RO when missing, removes the
#                                         leftovers of NAME
#   roots_in_place RO VER                 0: VER and its marker are there;
#                                         1: VER is not there; dies when VER
#                                         is there without marker
#   roots_check_space DIR NEED [DETAIL]   dies when DIR's file system has
#                                         less than NEED bytes free
#   roots_complete RO VER MARKER_TEXT     renames VER.partial to VER, then
#                                         writes the marker
#   roots_activate RO NAME VER ACTIVATE   ACTIVATE 1: points NAME@current at
#                                         VER; 0: logs that it stays

log() { echo "[$ROOTS_LOG] $*"; }
die() { echo "[$ROOTS_LOG] ERROR: $*" >&2; exit 1; }
roots_own() { chown -h "${PUID:-500}:${PGID:-500}" "$@"; }

roots_check_word() {
  case "$2" in *[!A-Za-z0-9._-]*|.*) die "$1 '$2': only letters, digits, '.', '_' and '-'" ;; esac
}

# The records (README.md of the repository, "Build and settings records"):
# build.json was written into the image when it was built
# (/build-info/build.json); it is copied with the given image name. Returns
# non-zero on failure; the caller adds its settings with record_setting and
# writes them with record_write_settings. Call it in a subshell: it sources
# record.sh.
roots_records_begin() {
  # shellcheck source=build-info/record.sh
  . /record.sh || return 1
  # shellcheck disable=SC2034 # read by record.sh
  RECORD_OWNER="${PUID:-500}:${PGID:-500}"
  _rr_tmp=$(mktemp) || return 1
  jq --arg image "$1" '.image = $image' /build-info/build.json > "$_rr_tmp" \
    && record_install_build "$_rr_tmp" "$2"
  _rr_ok=$?
  rm -f "$_rr_tmp"
  [ "$_rr_ok" = 0 ] || return 1
  record_begin "$1"
}

roots_prepare() {
  if [ ! -d "$1" ]; then
    mkdir -p "$1"; roots_own "$1"
  fi
  # Leftovers of an interrupted run for this root only (any version)
  for _rp in "$1/$2@"*.partial "$1/.$2@current."*; do
    [ -e "$_rp" ] || [ -L "$_rp" ] || continue
    log "removing leftover $(basename "$_rp")"
    rm -rf "$_rp"
  done
}

roots_in_place() {
  if [ -d "$1/$2" ] && [ -f "$1/.$2.complete" ]; then
    log "$2 is in place"
    return 0
  elif [ -e "$1/$2" ]; then
    die "$1/$2 exists but was not completed by $ROOTS_MAKER (no .$2.complete); it is left alone. Remove or rename it to $ROOTS_ACTION $2"
  fi
  return 1
}

roots_check_space() {
  _rs_free=$(( $(df -Pk "$1" | awk 'NR==2 {print $4}') * 1024 ))
  [ "$_rs_free" -ge "$2" ] || die "not enough space in $1: $((_rs_free / 1048576)) MiB free, $(($2 / 1048576)) MiB needed${3:-}. Free space (old versions: the NFS server's tool) and restart"
}

roots_complete() {
  mv "$1/$2.partial" "$1/$2"
  echo "$3" > "$1/.$2.complete.tmp"; roots_own "$1/.$2.complete.tmp"; mv -f "$1/.$2.complete.tmp" "$1/.$2.complete"
}

# Point <name>@current at the version: a new link under a temporary name,
# renamed over the old one (rename(2) replaces the link itself, never what it
# points to). "mv -T": without it mv would move the new link into the
# directory the old link points to. Busybox's mv renames with -T when the
# source resolves to a directory, which it does here; the Dockerfiles check
# this when the image is built.
roots_activate() {
  _ra_cur=$1/$2@current
  if [ "$4" = 0 ]; then
    log "ROOT_ACTIVATE=0: $3 staged, $(basename "$_ra_cur") left at $(readlink "$_ra_cur" 2>/dev/null || echo nothing)"
    return 0
  fi
  if [ "$(readlink "$_ra_cur" 2>/dev/null || true)" = "$3" ]; then
    log "$(basename "$_ra_cur") already points to $3"
    return 0
  fi
  if [ -e "$_ra_cur" ] && [ ! -L "$_ra_cur" ]; then
    die "$_ra_cur exists and is not a symlink; left alone"
  fi
  _ra_t=$1/.$2@current.$$
  ln -s "$3" "$_ra_t"
  roots_own "$_ra_t"
  mv -T -f "$_ra_t" "$_ra_cur" || { rm -f "$_ra_t"; die "cannot replace $_ra_cur"; }
  log "$(basename "$_ra_cur") -> $3"
}
