#!/bin/sh
# Runs each time the roots-local image starts: builds, on the host it runs
# on, the root file systems that ROOTS_LOCAL lists, one after the other,
# from the distributor's own download, into the NFS server's read-only
# directory (README.md, "Local build image"). The roots stay on that host.
#
# Environment:
#   ROOTS_LOCAL         the roots to build, separated by spaces or commas;
#                       empty (default): nothing is built, the records are
#                       written, exit 0
#   ROOTS_LOCAL_CPUS    CPU limit of the build, e.g. 1.5; empty (default):
#                       half of the CPUs this container may use
#   ROOTS_LOCAL_MEMORY  memory limit of the build, bytes or with k, m, g
#                       (1024-based), e.g. 3g; empty (default): half of the
#                       host's memory
#   PUID, PGID          owner of what this script makes outside a root
#                       (ro/, links, markers, records); default 500
# Mount: the NFS data directory (the one that holds ro/) at /out. Needs a
# privileged container: it registers QEMU, sets its own cgroup limits, and
# the builds use loop devices and chroots (also the host's /dev mounted on
# /dev).
#
# What it does, in this order:
#   1. takes the lock /out/.roots-local/lock (flock): a second copy waits
#      until the first has finished
#   2. removes a QEMU registration that a run killed before its end left
#      (the marker /out/.roots-local/binfmt-added-<arch> names it)
#   3. limits itself: moves into a cgroup of its own below the container's
#      and sets its CPU limit (cpu.max) and memory limit (memory.max):
#      half of the host's CPUs and memory unless ROOTS_LOCAL_CPUS /
#      ROOTS_LOCAL_MEMORY say otherwise; the container's own limits, when
#      lower, still apply. Its CPU weight against other services is the
#      container's own option (cpu_shares)
#   4. writes the records /out/build-info/roots-local/build.json and
#      settings.json
#   5. builds each listed root with its recipe (local/<name>.sh beside this
#      script); for a root of another architecture than the host's, it
#      registers QEMU from this image when the host has no registration for
#      it, and removes that registration again at the end
# A failed root does not stop the next one; the exit status is 1 when one
# failed. Log lines start with [roots-local].
#
# A recipe is a sh file that, when sourced, only sets ROOT_ARCH (arm64 or
# amd64) and defines the function recipe_build, which is called with the
# root's name in a subshell (lib.sh's functions and OUT, RO, STATE and JOBS,
# the number of parallel jobs that fits the CPU limit, are there).
set -eu

ROOTS_LOG=roots-local
ROOTS_MAKER="this image"
ROOTS_ACTION=build
HERE=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=roots-build/lib.sh
. "$HERE/lib.sh"

OUT=/out
# shellcheck disable=SC2034 # for the recipes
RO=$OUT/ro
STATE=$OUT/.roots-local
REC=$OUT/build-info/roots-local
RECIPES=$HERE/local
BINFMT=/proc/sys/fs/binfmt_misc
err() { echo "[$ROOTS_LOG] ERROR: $*" >&2; }

# --- settings ------------------------------------------------------------------
LIST=$(printf '%s' "${ROOTS_LOCAL:-}" | tr ',' ' ')
set -f
# shellcheck disable=SC2086 # split into words on purpose
set -- $LIST
set +f
LIST=$*
for name in $LIST; do roots_check_word ROOTS_LOCAL "$name"; done

# millicpus CPUS: 1.5 -> 1500; empty when it is not a positive number
millicpus() {
  case "$1" in ''|*[!0-9.]*|*.*.*|.) return 0 ;; esac
  awk -v c="$1" 'BEGIN { m = int(c * 1000 + 0.5); if (m > 0) print m }'
}
# bytes SIZE: 3g -> 3221225472; empty when it is not a size
bytes() {
  case "$1" in
    *[kK]) n=${1%?} f=1024 ;;
    *[mM]) n=${1%?} f=1048576 ;;
    *[gG]) n=${1%?} f=1073741824 ;;
    *) n=$1 f=1 ;;
  esac
  case "$n" in ''|*[!0-9]*) return 0 ;; esac
  awk -v n="$n" -v f="$f" 'BEGIN { b = n * f; if (b > 0) printf "%.0f\n", b }'
}
CPUS_SET=${ROOTS_LOCAL_CPUS:-}
MEM_SET=${ROOTS_LOCAL_MEMORY:-}
if [ -n "$CPUS_SET" ]; then
  [ -n "$(millicpus "$CPUS_SET")" ] || die "ROOTS_LOCAL_CPUS '$CPUS_SET': a number of CPUs, e.g. 2 or 1.5, or empty"
fi
if [ -n "$MEM_SET" ]; then
  [ -n "$(bytes "$MEM_SET")" ] || die "ROOTS_LOCAL_MEMORY '$MEM_SET': bytes, or a number with k, m or g, e.g. 3g, or empty"
fi

if [ ! -d "$OUT" ]; then
  [ -n "$LIST" ] || { log "ROOTS_LOCAL is empty and $OUT is not mounted: nothing to do"; exit 0; }
  die "$OUT is not mounted"
fi

# --- 1. lock -------------------------------------------------------------------
if [ ! -d "$STATE" ]; then
  mkdir -p "$STATE"; roots_own "$STATE"
fi
exec 9>>"$STATE/lock"
if ! flock -n 9; then
  log "another roots-local run holds $STATE/lock; waiting for it to finish"
  flock 9
fi

# --- 2. QEMU registrations -------------------------------------------------------
# Ours are named roots-local-qemu-<machine>-<random>: a name nothing else
# uses, so this image never removes a registration that another program
# made, another program that looks for qemu-<machine> does not take ours for
# its own, and two copies of this image on one host with different data
# directories (so different locks) each add and remove their own. Each is
# announced by its marker before it is registered.
machine_of() {
  case "$1" in amd64) echo x86_64 ;; arm64) echo aarch64 ;; *) return 1 ;; esac
}
binfmt_ready() {
  [ -e "$BINFMT/register" ] || mount -t binfmt_misc binfmt_misc "$BINFMT" 2>/dev/null || true
  [ -e "$BINFMT/register" ]
}
# unregister ENTRY MARKER: removes our registration ENTRY, then its marker
unregister() {
  if [ -e "$BINFMT/$1" ]; then
    echo -1 > "$BINFMT/$1" 2>/dev/null || { err "cannot remove the QEMU registration $1; $2 is kept for the next start"; return 1; }
  fi
  rm -f "$2"
}
for m in "$STATE"/binfmt-added-*; do
  [ -f "$m" ] || continue
  e=$(cat "$m")
  case "$e" in
    roots-local-qemu-*[!A-Za-z0-9_-]*|roots-local-qemu-) err "$m names '$e', not a registration of this image; removed"; rm -f "$m"; continue ;;
    roots-local-qemu-*) ;;
    *) err "$m names '$e', not a registration of this image; removed"; rm -f "$m"; continue ;;
  esac
  binfmt_ready || true
  if [ -e "$BINFMT/$e" ]; then
    unregister "$e" "$m" && log "removed the QEMU registration $e, left by a run that was stopped before its end"
  else
    rm -f "$m"
  fi
done

ADDED=
# emulation ARCH: programs of ARCH can run (native, a registration that is
# there, or one added now)
emulation() {
  _m=$(machine_of "$1") || { err "architecture '$1': amd64 or arm64"; return 1; }
  [ "$_m" != "$(uname -m)" ] || return 0
  binfmt_ready || { err "binfmt_misc is not available (kernel without it, or the container is not privileged): $1 programs cannot run on this $(uname -m) host"; return 1; }
  [ "$(cat "$BINFMT/status")" = enabled ] || { err "binfmt_misc is disabled on this host ($BINFMT/status): $1 programs cannot run"; return 1; }
  _conf=/usr/lib/binfmt.d/qemu-$_m.conf
  [ -f "$_conf" ] || { err "this image has no QEMU for $1 ($_conf)"; return 1; }
  _magic=$(cut -d: -f5 "$_conf" | sed 's/\\x//g')
  for _f in "$BINFMT"/*; do
    _n=${_f##*/}
    case "$_n" in register|status) continue ;; esac
    [ "$(head -n 1 "$_f" 2>/dev/null)" = enabled ] || continue
    # another run of this image removes its own when it ends: not counted
    case "$_n" in roots-local-qemu-*) continue ;; esac
    if [ "$_n" = "qemu-$_m" ] || grep -qx "magic $_magic" "$_f"; then
      log "$1 programs run under the QEMU registration $_n that is there already ($(sed -n 's/^interpreter //p' "$_f"), flags $(sed -n 's/^flags: //p' "$_f"))"
      case "$(sed -n 's/^flags: //p' "$_f")" in
        *F*) ;;
        *) log "WARNING: $_n has no F flag: its interpreter must then be inside the root for programs in a chroot to run" ;;
      esac
      return 0
    fi
  done
  _e=roots-local-qemu-$_m-$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')
  _mk=$STATE/binfmt-added-$1
  if ! { echo "$_e" > "$_mk.tmp" && mv -f "$_mk.tmp" "$_mk"; }; then
    err "cannot write $_mk"; return 1
  fi
  # Debian's registration (qemu-user-binfmt) under our own name; its flag F
  # opens the interpreter now, so it also runs inside a chroot
  if ! sed "s/^:qemu-$_m:/:$_e:/" "$_conf" | tr -d '\n' > "$BINFMT/register"; then
    rm -f "$_mk"
    err "cannot register QEMU for $1 programs"
    return 1
  fi
  ADDED="$ADDED $1:$_e"
  log "registered QEMU $(dpkg-query -W -f '${Version}' qemu-user 2>/dev/null) for $1 programs as $_e (removed again at the end)"
}

child=
cleanup() {
  st=$?
  [ -z "$child" ] || kill "$child" 2>/dev/null || true
  for a in $ADDED; do
    unregister "${a#*:}" "$STATE/binfmt-added-${a%%:*}" && log "removed the QEMU registration ${a#*:}" || st=1
  done
  ADDED=
  exit "$st"
}
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT

# --- 3. limits -------------------------------------------------------------------
# Relative to the host by default (the same image runs on hosts of any
# size), absolute when ROOTS_LOCAL_CPUS / ROOTS_LOCAL_MEMORY give a value.
# Compose's cpus and mem_limit take fixed numbers only, so the share is
# worked out here, at start.
#
# Where: a cgroup (v2) of its own below the container's. A container in its
# own cgroup namespace cannot change the limits of its own cgroup (the
# kernel's nsdelegate rule: those files belong to the parent), but it may
# make child cgroups and limit them. So every process of the container is
# moved into <container cgroup>/roots-local, the cpu and memory controllers
# are enabled for it, and its cpu.max and memory.max are set; everything the
# build starts stays in it. Limits given in the container's own options
# (Compose cpus, mem_limit) still apply above it, so the lower of the two
# wins. The CPU weight against other containers is the container's own
# (Compose cpu_shares) for the same reason.
HOST_CPUS=$(nproc)
HOST_MEM=$(awk '/^MemTotal:/ {printf "%.0f\n", $2 * 1024}' /proc/meminfo)
if [ -n "$CPUS_SET" ]; then
  want_mc=$(millicpus "$CPUS_SET"); cpu_why="ROOTS_LOCAL_CPUS"
else
  want_mc=$((HOST_CPUS * 500)); cpu_why="half of the $HOST_CPUS CPUs this container may use"
fi
if [ -n "$MEM_SET" ]; then
  want_mem=$(bytes "$MEM_SET"); mem_why="ROOTS_LOCAL_MEMORY"
else
  want_mem=$(awk -v m="$HOST_MEM" 'BEGIN { printf "%.0f\n", m / 2 }'); mem_why="half of the host's $((HOST_MEM / 1048576)) MiB"
fi
cpus_txt() { awk -v m="$1" 'BEGIN { printf "%g", m / 1000 }'; }

limit_cg() {
  [ -f /sys/fs/cgroup/cgroup.controllers ] || return 1
  _p=$(sed -n 's/^0:://p' /proc/self/cgroup)
  [ -n "$_p" ] || return 1
  _top=/sys/fs/cgroup${_p%/}
  # the host's root cgroup has no cpu.max: never touch the host's own
  [ -f "$_top/cpu.max" ] || return 1
  case " $(cat "$_top/cgroup.controllers") " in *" cpu "*" memory "*) ;; *) return 1 ;; esac
  _b=$_top/roots-local
  [ -d "$_b" ] || mkdir "$_b" || return 1
  # this shell first: what it starts from now on is born in the new cgroup
  echo $$ > "$_b/cgroup.procs" || return 1
  while read -r _pid; do
    echo "$_pid" > "$_b/cgroup.procs" 2>/dev/null || true
  done < "$_top/cgroup.procs"
  echo "+cpu +memory" > "$_top/cgroup.subtree_control" || return 1
  echo "$((want_mc * 100)) 100000" > "$_b/cpu.max" || return 1
  echo "$want_mem" > "$_b/memory.max" || return 1
  # swap at most as much again, as Docker's --memory does
  if [ -f "$_b/memory.swap.max" ]; then echo "$want_mem" > "$_b/memory.swap.max" || true; fi
  # the container's own limits, when it has lower ones
  CONTAINER_LIMITS=
  read -r _q _per < "$_top/cpu.max"
  if [ "$_q" != max ] && [ $((_q * 1000 / _per)) -lt "$want_mc" ]; then
    CONTAINER_LIMITS="$CONTAINER_LIMITS; the container's own CPU limit, $(cpus_txt $((_q * 1000 / _per))), is lower and applies"
  fi
  _m=$(cat "$_top/memory.max")
  if [ "$_m" != max ] && [ "$_m" -lt "$want_mem" ]; then
    CONTAINER_LIMITS="$CONTAINER_LIMITS; the container's own memory limit, $((_m / 1048576)) MiB, is lower and applies"
  fi
}
if limit_cg 2>/dev/null; then
  log "limits of the build: $(cpus_txt "$want_mc") CPUs ($cpu_why), $((want_mem / 1048576)) MiB memory ($mem_why)$CONTAINER_LIMITS"
  CPU_EFFECT="limit $(cpus_txt "$want_mc") CPUs ($cpu_why)"
  MEM_EFFECT="limit $((want_mem / 1048576)) MiB ($mem_why)"
else
  # without a cgroup v2 it may change (an unprivileged container, a cgroup
  # v1 host) only the priority of this script and what it starts is lowered
  renice -n 10 -p $$ >/dev/null 2>&1 || true
  log "WARNING: cannot make a limited cgroup in this container (needs cgroup v2 and a privileged container); the build runs at a lower priority (nice 10) without a CPU or memory limit of its own: give the container limits"
  CPU_EFFECT="not applied: no cgroup v2 this container may change; nice 10 only"
  MEM_EFFECT="not applied: no cgroup v2 this container may change"
fi
# for the recipes: parallel jobs that fit the CPU limit (make -j, xz -T)
# shellcheck disable=SC2034 # for the recipes
JOBS=$(( (want_mc + 999) / 1000 ))

# --- 4. records ------------------------------------------------------------------
write_records() (
  roots_records_begin roots-local "$REC" || exit 1
  if [ -n "$LIST" ]; then
    record_setting ROOTS_LOCAL "$LIST" "" "builds: $LIST"
  else
    record_setting ROOTS_LOCAL "" "" "no root is built"
  fi
  record_setting ROOTS_LOCAL_CPUS "$CPUS_SET" "" "$CPU_EFFECT"
  record_setting ROOTS_LOCAL_MEMORY "$MEM_SET" "" "$MEM_EFFECT"
  record_setting PUID "${PUID:-500}" 500
  record_setting PGID "${PGID:-500}" 500
  record_write_settings "$REC"
)
write_records || err "could not write the records in $REC"

# --- 5. the roots ----------------------------------------------------------------
if [ -z "$LIST" ]; then
  log "ROOTS_LOCAL is empty: no root to build"
  exit 0
fi
known=
for r in "$RECIPES"/*.sh; do
  if [ -f "$r" ]; then known="$known ${r##*/}"; fi
done
known=$(echo "$known" | sed 's/\.sh//g; s/^ //')
failed=0
for name in $LIST; do
  recipe=$RECIPES/$name.sh
  if [ ! -f "$recipe" ]; then
    err "unknown root '$name' in ROOTS_LOCAL; this image builds: ${known:-no root yet}"
    failed=$((failed + 1)); continue
  fi
  # shellcheck disable=SC1090 # a recipe of this image
  arch=$(. "$recipe" && echo "${ROOT_ARCH:-}") || arch=
  case "$arch" in
    amd64|arm64) ;;
    *) err "$name: its recipe sets no ROOT_ARCH (amd64 or arm64)"; failed=$((failed + 1)); continue ;;
  esac
  emulation "$arch" || { err "$name: not built"; failed=$((failed + 1)); continue; }
  log "$name ($arch): building"
  # in the background, so that a stop signal reaches this script at once
  # shellcheck disable=SC1090 # a recipe of this image
  ( . "$recipe"; recipe_build "$name" ) &
  child=$!
  if wait "$child"; then
    log "$name: done"
  else
    err "$name: failed"
    failed=$((failed + 1))
  fi
  child=
done
[ "$failed" = 0 ] || die "$failed of $(echo "$LIST" | wc -w) roots failed"
log "done"
