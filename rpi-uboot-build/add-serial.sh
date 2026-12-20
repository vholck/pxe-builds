#!/bin/bash
# The per-device folder tftp/<serial>/ for one Pi, from the files a build of its
# model left in <OUT_DIR>/generic-<MODEL>: by hand for one more Pi of a model
# that is already built, and by build.sh when SERIAL is set (the only code that
# makes such a folder). A folder that exists is left alone, so that files changed
# by hand in it survive; ADD_SERIAL_REFRESH=1 (build.sh sets it) writes the
# model's files into it again.
set -eu

: "${1:?Usage: add-serial.sh <MODEL> <SERIAL> [OUT_DIR]}"
: "${2:?Usage: add-serial.sh <MODEL> <SERIAL> [OUT_DIR]}"
MODEL="$1"
SERIAL="$2"
OUT_DIR="${3:-./out}"
GENERIC="$OUT_DIR/generic-${MODEL}"

if [ ! -d "$GENERIC" ]; then
  echo "ERROR: $GENERIC not found — run the build first (MODEL=${MODEL})"
  exit 1
fi

if [ -d "$OUT_DIR/tftp/$SERIAL" ] && [ "${ADD_SERIAL_REFRESH:-0}" != 1 ]; then
  echo "Serial $SERIAL already exists at $OUT_DIR/tftp/$SERIAL"
  exit 0
fi

mkdir -p "$OUT_DIR/tftp/$SERIAL/overlays"

for f in "$GENERIC"/*.bin "$GENERIC"/*.elf "$GENERIC"/*.dat "$GENERIC"/*.txt "$GENERIC"/*.dtb; do
  [ -f "$f" ] || continue
  cp "$f" "$OUT_DIR/tftp/$SERIAL/$(basename "$f")"
done

for f in "$GENERIC/overlays"/*.dtbo; do
  [ -f "$f" ] || continue
  cp "$f" "$OUT_DIR/tftp/$SERIAL/overlays/$(basename "$f")"
done

echo "Created $OUT_DIR/tftp/$SERIAL"
