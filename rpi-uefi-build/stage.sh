#!/bin/sh
# Entry point of the rpi-uefi stage image (Dockerfile.stage). Runs each time
# the image starts.
#
# Every Pi listed in RPI5_UEFI_SERIALS / RPI4_UEFI_SERIALS / RPI3_UEFI_SERIALS
# gets a <serial>/ directory in the TFTP root holding the UEFI firmware. The Pi bootloader prefers
# that directory over the flat U-Boot files, so listed Pis boot UEFI and all
# others keep booting U-Boot. Removing a serial from the list removes its
# directory the next time the image runs.
#
# It also publishes build-info/rpi-uefi/: build.json (what was built, written
# by build.sh), the manifest published-files, and settings.json (the settings
# of this start).
set -eu

OUT=/out
SRC=/assets/uefi
# Marks a directory as created by this script. Directories without it (for
# example a hand-made per-device override) are never modified or removed.
MARK=.rpi-uefi-stage

own() { chown "${PUID:-500}:${PGID:-500}" "$@"; }

# ── build-info/rpi-uefi/ ─────────────────────────────────────────────────────
# The files of /assets/tftp (build-info/rpi-uefi/build.json), copied under a
# temporary name and renamed, owner set file by file (the other stage
# containers work in the same directory at the same time). Files an earlier
# version of this image published and this one no longer ships are removed,
# only names from the manifest the previous run left behind.
cd /assets/tftp
find . -type f | while read -r f; do
  f=${f#./}
  mkdir -p "$OUT/$(dirname "$f")"
  cp "$f" "$OUT/$f.stage-tmp"
  own "$OUT/$f.stage-tmp"
  mv -f "$OUT/$f.stage-tmp" "$OUT/$f"
done
find . -type d | while read -r d; do own "$OUT/$d"; done
MANIFEST=$OUT/build-info/rpi-uefi/published-files
mkdir -p "$OUT/build-info/rpi-uefi"
find . -type f | sed 's|^\./||' | sort > /tmp/published-files
if [ -f "$MANIFEST" ]; then
  while read -r f; do
    case "$f" in ''|/*|*..*) continue ;; esac
    grep -qxF "$f" /tmp/published-files && continue
    [ -f "$OUT/$f" ] || continue
    rm -f "$OUT/$f"
    echo "[rpi-uefi-stage] removed $f (no longer published)"
    d=$(dirname "$f")
    while [ "$d" != . ] && rmdir "$OUT/$d" 2>/dev/null; do d=$(dirname "$d"); done
  done < "$MANIFEST"
fi
cp /tmp/published-files "$MANIFEST.stage-tmp"
own "$MANIFEST.stage-tmp"
mv -f "$MANIFEST.stage-tmp" "$MANIFEST"
cd /

# ── <serial>/ directories ────────────────────────────────────────────────────
wanted=""

# stage_model MODEL SERIALS: also leaves the serials it staged in "staged" and
# the number of entries it skipped in "skipped", for the record.
stage_model() {
  model=$1
  serials=$2
  staged=""
  skipped=0
  for serial in $serials; do
    serial=$(printf '%s' "$serial" | tr 'A-F' 'a-f')
    if ! printf '%s' "$serial" | grep -Eq '^[0-9a-f]{8}$'; then
      echo "[rpi-uefi-stage] WARNING: '$serial' is not an 8-digit hex serial; skipped" >&2
      skipped=$((skipped + 1))
      continue
    fi
    case " $wanted " in *" $serial "*)
      echo "[rpi-uefi-stage] WARNING: $serial is listed more than once; keeping the first" >&2
      skipped=$((skipped + 1))
      continue ;;
    esac
    dir="$OUT/$serial"
    if [ -e "$dir" ] && [ ! -f "$dir/$MARK" ]; then
      # One bad entry must not fail the stage (a TFTP server may wait for it), so warn and carry on.
      echo "[rpi-uefi-stage] WARNING: $dir exists and was not created by this stage; left alone. Remove it to use the staged UEFI firmware." >&2
      skipped=$((skipped + 1))
      continue
    fi
    wanted="$wanted $serial"
    staged="${staged:+$staged }$serial"
    tmp="$OUT/.$serial.stage-tmp"
    rm -rf "$tmp"
    cp -r "$SRC/$model" "$tmp"
    echo "$model" > "$tmp/$MARK"
    # Ownership is set here, on the directory this script made, and not with a
    # "chown -R" over the whole TFTP root: the other stage containers work in it at
    # the same time, and a file of theirs that disappears mid-run fails the chown
    # and with it this stage, which may keep the TFTP server from starting.
    chown -R "${PUID:-500}:${PGID:-500}" "$tmp"
    rm -rf "$dir"
    mv "$tmp" "$dir"
    echo "[rpi-uefi-stage] $serial -> UEFI ($model, $(grep -h '^built=' "$dir/$model-uefi.txt"))"
  done
}

stage_model rpi5 "${RPI5_UEFI_SERIALS:-}"
rpi5_staged=$staged rpi5_skipped=$skipped
stage_model rpi4 "${RPI4_UEFI_SERIALS:-}"
rpi4_staged=$staged rpi4_skipped=$skipped
stage_model rpi3 "${RPI3_UEFI_SERIALS:-}"
rpi3_staged=$staged rpi3_skipped=$skipped

# Remove directories staged earlier for Pis that are no longer listed.
for mark in "$OUT"/*/"$MARK"; do
  [ -f "$mark" ] || continue
  dir=$(dirname "$mark")
  serial=$(basename "$dir")
  case " $wanted " in
    *" $serial "*) ;;
    *) rm -rf "$dir"; echo "[rpi-uefi-stage] $serial removed (no longer listed)" ;;
  esac
done

[ -n "$wanted" ] || echo "[rpi-uefi-stage] no UEFI directories staged; Pis without one boot U-Boot"

# build-info/rpi-uefi/settings.json: the settings this run used (README.md of
# the repository, "Build and settings records"). Each serial list is recorded
# as staged (lower case, without the entries skipped), with the count of Pis
# that boot UEFI as its effect. Not in the manifest: written here, not
# shipped, and replaced at every start. In a subshell and guarded, so it never
# stops the staging.
# uefi_effect PI COUNT SKIPPED: "2 Pi 4s boot UEFI; 1 entry skipped (see the log)"
uefi_effect() {
  case "$2" in
    0) e="no $1 boots UEFI" ;;
    1) e="1 $1 boots UEFI" ;;
    *) e="$2 ${1}s boot UEFI" ;;
  esac
  case "$3" in
    0) ;;
    1) e="$e; 1 entry skipped (see the log)" ;;
    *) e="$e; $3 entries skipped (see the log)" ;;
  esac
  printf '%s' "$e"
}
# shellcheck disable=SC2086  # word splitting is the point: one word per serial
count() { set -- $1; echo $#; }
write_records() (
  # shellcheck source=build-info/record.sh
  . /record.sh
  RECORD_OWNER="${PUID:-500}:${PGID:-500}"
  record_begin rpi-uefi
  record_setting RPI5_UEFI_SERIALS "$rpi5_staged" "" "$(uefi_effect "Pi 5" "$(count "$rpi5_staged")" "$rpi5_skipped")"
  record_setting RPI4_UEFI_SERIALS "$rpi4_staged" "" "$(uefi_effect "Pi 4" "$(count "$rpi4_staged")" "$rpi4_skipped")"
  record_setting RPI3_UEFI_SERIALS "$rpi3_staged" "" "$(uefi_effect "Pi 3" "$(count "$rpi3_staged")" "$rpi3_skipped")"
  record_setting PUID "${PUID:-500}" 500
  record_setting PGID "${PGID:-500}" 500
  record_write_settings "$OUT/build-info/rpi-uefi"
)
write_records || echo "[rpi-uefi-stage] could not write the records in $OUT/build-info/rpi-uefi" >&2

echo "[rpi-uefi-stage] done"
