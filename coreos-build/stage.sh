#!/bin/sh
# Runs each time the coreos stage image starts. Publishes what was built
# into this image to the TFTP root:
#   ipxe/fcos.ipxe                          boots Fedora CoreOS (live PXE)
#   ipxe/custom/custom.ipxe                 the CoreOS menu inside netboot.xyz
#   ipxe/coreos/fedora-coreos-stable.ipxe   newest stable release (generated in CI)
#   coreos/initrd/fedora-coreos-<version>-aarch64.cpio
#                                           Pi 5 extra initrds, last six stable releases
#   coreos/ignition/README.txt              how to add Ignition configs
#   build-info/coreos/                      what was built, from which sources
#                                           (build.json), and settings.json
#   ipxe/coreos/mirror.ipxe                (written here only when missing) the
#                                           release kept on this server; the
#                                           mirror mode fills it in
# Files in coreos/ignition/ other than the README are the user's and never touched.
#
# COREOS_MODE=mirror runs mirror.sh instead: a copy of the release's live PXE
# files on the boot server (see there).
set -eu

if [ "${COREOS_MODE:-stage}" = mirror ]; then exec /bin/sh /mirror.sh; fi
[ "${COREOS_MODE:-stage}" = stage ] || { echo "[coreos-stage] COREOS_MODE '${COREOS_MODE}' is not stage or mirror" >&2; exit 1; }

SRC=/assets/tftp
OUT=/out

own() { chown "${PUID:-500}:${PGID:-500}" "$@"; }

echo "[coreos-stage] publishing $(cat "$SRC/build-info/coreos/releases" | tr '\n' ' ')"

# build-info/coreos/settings.json: the settings this run uses (README.md of
# the repository, "Build and settings records"). Not in the manifest: it is
# written here, not shipped, and replaced at every start. In a subshell and
# guarded, so it never stops the staging.
write_records() (
  # shellcheck source=build-info/record.sh
  . /record.sh
  RECORD_OWNER="${PUID:-500}:${PGID:-500}"
  record_begin coreos
  record_setting PUID "${PUID:-500}" 500
  record_setting PGID "${PGID:-500}" 500
  record_write_settings "$OUT/build-info/coreos"
)
write_records || echo "[coreos-stage] could not write the records in $OUT/build-info/coreos" >&2

# Copy to a temporary name and rename, so a client never downloads a
# half-written file. Ownership file by file: the other stage containers work
# on the same directory at the same time (see ipxe-build/stage.sh).
cd "$SRC"
find . -type f | while read -r f; do
  f=${f#./}
  mkdir -p "$OUT/$(dirname "$f")"
  cp "$f" "$OUT/$f.stage-tmp"
  own "$OUT/$f.stage-tmp"
  mv -f "$OUT/$f.stage-tmp" "$OUT/$f"
done
find . -type d | while read -r d; do own "$OUT/$d"; done

# Remove files an earlier version of this image published and this one no
# longer ships (old releases' extra initrds). Only names from the manifest the
# previous run left behind are touched.
MANIFEST=$OUT/build-info/coreos/published-files
find . -type f | sed 's|^\./||' | sort > /tmp/published-files
if [ -f "$MANIFEST" ]; then
  while read -r f; do
    case "$f" in ''|/*|*..*) continue ;; esac
    grep -qxF "$f" /tmp/published-files && continue
    [ -f "$OUT/$f" ] || continue
    rm -f "$OUT/$f"
    echo "[coreos-stage] removed $f (no longer published)"
    d=$(dirname "$f")
    while [ "$d" != . ] && rmdir "$OUT/$d" 2>/dev/null; do d=$(dirname "$d"); done
  done < "$MANIFEST"
fi
cp /tmp/published-files "$MANIFEST.stage-tmp"
own "$MANIFEST.stage-tmp"
mv -f "$MANIFEST.stage-tmp" "$MANIFEST"

# fcos.ipxe reads ipxe/coreos/mirror.ipxe at every boot. The mirror mode
# writes it; without that service it would be missing, so an empty one is put
# there (never over an existing one, and not in the manifest).
if [ ! -e "$OUT/ipxe/coreos/mirror.ipxe" ]; then
  printf '#!ipxe\n# No Fedora CoreOS release is kept on this server (coreos image, mirror mode).\n' > "$OUT/ipxe/coreos/mirror.ipxe.stage-tmp"
  own "$OUT/ipxe/coreos/mirror.ipxe.stage-tmp"
  mv -f "$OUT/ipxe/coreos/mirror.ipxe.stage-tmp" "$OUT/ipxe/coreos/mirror.ipxe"
fi

echo "[coreos-stage] done"
