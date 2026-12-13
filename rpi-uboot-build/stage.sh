#!/bin/sh
# Entry point of the rpi-uboot stage image (Dockerfile.stage). Runs each time
# the image starts and publishes the prebuilt Raspberry Pi boot
# files (firmware, device trees, U-Boot, shared config.txt) into the TFTP root.
set -eu

SRC=/assets/tftp
OUT=/out

echo "[rpi-uboot-stage] publishing to the TFTP root:"
# what was built, from the build record; from the older per-model files
# build-info/rpi-uboot/<model>.txt when the record is missing or is not one
# (an image from before the records)
built=
if [ -s "$SRC/build-info/rpi-uboot/build.json" ] && command -v jq >/dev/null 2>&1; then
  built=$(jq -r 'if .format == 1 then .components[]
      | "\(.name) for \((.for // ["every model"]) | join(" ")): \([.version, ((.commit // "")[0:12])] | map(select(. != null and . != "")) | join(" "))\(if .built then ", built \(.built)" else "" end)\(if (.patches | length) > 0 then ", \(.patches | length) patches" else "" end)"
    else empty end' "$SRC/build-info/rpi-uboot/build.json" 2>/dev/null) || built=
fi
if [ -n "$built" ]; then
  printf '%s\n' "$built"
else
  cat "$SRC"/build-info/rpi-uboot/*.txt 2>/dev/null || true
fi

# Copy to a temporary name and rename, so a client never downloads a half-written
# file. Anything else in the TFTP root, including per-device {serial}/ override
# directories, is left alone. config.txt and its copy tryboot.txt go last: they
# point at rpi/, which has to be complete before a Pi reads them.
# Ownership is set file by file, on what this script wrote. The stage
# containers of a deployment may run at the same time on the same directory: a
# "chown -R" over all of it fails when another stage renames one of its
# temporary files in that moment, and a failed stage would keep the TFTP
# server from starting where it waits for the stages (examples/compose).
own() { chown "${PUID:-500}:${PGID:-500}" "$@"; }

# build-info/rpi-uboot/settings.json: the settings this run uses (README.md of
# the repository, "Build and settings records"); build.json is published with
# the other files below. Not in the manifest: it is written here, not shipped,
# and replaced at every start. In a subshell and guarded, so it never stops the
# staging.
write_records() (
  # shellcheck source=build-info/record.sh
  . /record.sh
  RECORD_OWNER="${PUID:-500}:${PGID:-500}"
  record_begin rpi-uboot
  record_setting PUID "${PUID:-500}" 500
  record_setting PGID "${PGID:-500}" 500
  record_write_settings "$OUT/build-info/rpi-uboot"
)
write_records || echo "[rpi-uboot-stage] could not write the records in $OUT/build-info/rpi-uboot" >&2

cd "$SRC"
{ find . -type f ! -path ./config.txt ! -path ./tryboot.txt; echo ./config.txt; echo ./tryboot.txt; } | while read -r f; do
  f=${f#./}
  mkdir -p "$OUT/$(dirname "$f")"
  cp "$f" "$OUT/$f.stage-tmp"
  own "$OUT/$f.stage-tmp"
  mv -f "$OUT/$f.stage-tmp" "$OUT/$f"
done
# the directories those files are in
find . -type d | while read -r d; do own "$OUT/$d"; done

# Remove files an earlier version of this image published and this one no longer
# ships. Only names from the manifest the previous run left behind are touched,
# so hand-placed files and other images' files are safe. Without a manifest
# (the first start) nothing is removed.
MANIFEST=$OUT/build-info/rpi-uboot/published-files
find . -type f | sed 's|^\./||' | sort > /tmp/published-files
if [ -f "$MANIFEST" ]; then
  while read -r f; do
    case "$f" in ''|/*|*..*) continue ;; esac
    grep -qxF "$f" /tmp/published-files && continue
    [ -f "$OUT/$f" ] || continue
    rm -f "$OUT/$f"
    echo "[rpi-uboot-stage] removed $f (no longer published)"
    # drop directories this left empty
    d=$(dirname "$f")
    while [ "$d" != . ] && rmdir "$OUT/$d" 2>/dev/null; do d=$(dirname "$d"); done
  done < "$MANIFEST"
fi
cp /tmp/published-files "$MANIFEST.stage-tmp"
own "$MANIFEST.stage-tmp"
mv -f "$MANIFEST.stage-tmp" "$MANIFEST"

echo "[rpi-uboot-stage] done"
