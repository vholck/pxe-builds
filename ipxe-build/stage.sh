#!/bin/sh
# Runs each time the ipxe-build image starts. Publishes what was built into
# this image: the iPXE binaries and boot scripts go to the TFTP root, and
# dnsmasq.conf is rendered with this host's network settings. Writes
# build-info/ipxe/settings.json (the settings of this start) beside the
# build.json the image carries.
set -eu

SRC=/assets/tftp
OUT=/out
CONF=/config

: "${LAN_GATEWAY:?}" "${LAN_NETMASK:?}" "${PXE_LAN_IP:?}" "${IPXE_CHAIN_URI:?}"

# netboot.xyz chained directly does not work with this iPXE: its menu sees a
# version mismatch and loads its own x86 iPXE binary ("Machine type 0x8664 is not
# supported" on a Pi, a replaced iPXE on x86). ipxe/netbootxyz.ipxe avoids that,
# so a setting that still names the bare site (an old deployment variable,
# for example) is pointed at the wrapper.
chain_effect=
case "${IPXE_CHAIN_URI%/}" in
  http://boot.netboot.xyz|https://boot.netboot.xyz)
    echo "[stage] IPXE_CHAIN_URI=${IPXE_CHAIN_URI} chains netboot.xyz directly, which does not work with this iPXE; using tftp://${PXE_LAN_IP}/ipxe/netbootxyz.ipxe instead"
    chain_effect="${IPXE_CHAIN_URI} was given, which chains netboot.xyz directly and does not work with this iPXE; replaced by the wrapper"
    IPXE_CHAIN_URI=tftp://${PXE_LAN_IP}/ipxe/netbootxyz.ipxe
    ;;
esac

# built FILTER OLDFILE: a value of the build record build-info/ipxe/build.json
# (a jq filter on it), or, when the record is missing, is not one or lacks
# the value, the older one-fact file build-info/ipxe/OLDFILE of an image from
# before the records. Empty when neither has it.
built() {
  _bv=
  if [ -s "$SRC/build-info/ipxe/build.json" ] && command -v jq >/dev/null 2>&1; then
    _bv=$(jq -r "if .format == 1 then first($1 | strings | select(. != \"\")) // empty else empty end" \
        "$SRC/build-info/ipxe/build.json" 2>/dev/null) || _bv=
  fi
  [ -n "$_bv" ] || _bv=$(cat "$SRC/build-info/ipxe/$2" 2>/dev/null) || _bv=
  printf '%s' "$_bv"
}
# the version label compiled into the binaries, and the user class their
# embedded script sends (the build setting IPXE_PRODUCT_NAME)
VERSION_EXTRA=$(built '.components[] | select(.name == "iPXE") | .options[] | select(.name == "VERSION_EXTRA") | .value' version.extra)
PRODUCT_NAME=$(built '.settings[] | select(.name == "IPXE_PRODUCT_NAME") | .value' product-name)

echo "[stage] publishing ${VERSION_EXTRA:-an iPXE build without a version label} to the TFTP root"

# Copy to a temporary name and rename, so a client never downloads a half-written
# file. Files that are not part of the image (Pi firmware, hand-placed ipxe/hosts/
# scripts) are left alone.
# Ownership is set file by file, on what this script wrote. The three stage
# containers of a deployment run at the same time on the same directory: a
# "chown -R" over all of it fails when another stage renames one of its
# temporary files in that moment, and a failed stage keeps dnsmasq from starting.
own() { chown "${PUID:-500}:${PGID:-500}" "$@"; }

cd "$SRC"
find . -type f | while read -r f; do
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
# so hand-placed files (ipxe/hosts/ scripts) and other images' files are safe.
# Without a manifest (the first start) nothing is removed.
MANIFEST=$OUT/build-info/ipxe/published-files
find . -type f | sed 's|^\./||' | sort > /tmp/published-files
if [ -f "$MANIFEST" ]; then
  while read -r f; do
    case "$f" in ''|/*|*..*) continue ;; esac
    grep -qxF "$f" /tmp/published-files && continue
    [ -f "$OUT/$f" ] || continue
    rm -f "$OUT/$f"
    echo "[stage] removed $f (no longer published)"
    # drop directories this left empty
    d=$(dirname "$f")
    while [ "$d" != . ] && rmdir "$OUT/$d" 2>/dev/null; do d=$(dirname "$d"); done
  done < "$MANIFEST"
fi
cp /tmp/published-files "$MANIFEST.stage-tmp"
own "$MANIFEST.stage-tmp"
mv -f "$MANIFEST.stage-tmp" "$MANIFEST"

# Matchbox (optional matchbox service, sharing dnsmasq's address): boot.ipxe
# chains ipxe/matchbox.ipxe after the per-device script. The file exists only
# while MATCHBOX_ENABLED=1, so without Matchbox no client tries to reach it.
# Not in the manifest above: it is written or removed here on every start.
case "${MATCHBOX_ENABLED:-0}" in
  1)
    cat > "$OUT/ipxe/matchbox.ipxe.stage-tmp" <<'EOF'
#!ipxe
# Written by the ipxe-build stage because MATCHBOX_ENABLED=1 (removed
# when it is not). Chained by ipxe/boot.ipxe after the per-device script.
# Matchbox listens on port 8080 of this boot server and answers with the iPXE
# script of the profile whose group matches this machine; for a machine no
# group matches it answers 404 and boot.ipxe goes on with the boot menu and
# the default (IPXE_CHAIN_URI). Same labels as Matchbox's own /boot.ipxe.
#
# How this script ends, for boot.ipxe:
#   - Matchbox has nothing for this machine (404, or no answer), or what
#     answered is not an iPXE script: one line says so, ${mbx_none} is 1 and
#     the status is success. A failure status here would make iPXE print
#     "Could not boot: Error 0x00000001" on every healthy boot of a machine
#     without a group.
#   - the profile's script ran and came back: its own status, without
#     ${mbx_none}; a failure there is a real one and iPXE's line is wanted.
#
# The answer is run only when it is an iPXE script. Under BIOS iPXE takes any
# file it knows no other type for as a PXE program and runs it: another server
# on that port that answered with a web page hung the machine. iPXE has no
# command that tests an image's type, so the answer is fetched, its bytes are
# put in a setting (imgset), and the first four, read as an IPv4 address, must
# be 35.33.105.112 ("#!ip"). Anything else is dropped, the TFTP log gets a
# request for ipxe/log/matchbox-answer-not-a-script, and boot.ipxe goes on.
imgfetch --name mbx-answer http://${next-server}:8080/ipxe?mac=${netX/mac:hexhyp}&uuid=${uuid}&serial=${serial:uristring}&hostname=${hostname:uristring}&domain=${domain:uristring}&arch=${buildarch:uristring} || goto none
imgset --keep mbx_head mbx-answer || goto not_a_script
iseq ${mbx_head:ipv4} 35.33.105.112 || goto not_a_script
clear mbx_head
chain --autofree mbx-answer && exit ||
exit 1

:none
echo Matchbox has no profile for this machine (the line above is its answer); going on.
set mbx_none 1
exit

:not_a_script
echo Port 8080 of ${next-server} answered with something that is not an iPXE script; not run.
imgfree mbx-answer ||
clear mbx_head
imgfetch tftp://${next-server}/ipxe/log/matchbox-answer-not-a-script ||
set mbx_none 1
exit
EOF
    own "$OUT/ipxe/matchbox.ipxe.stage-tmp"
    mv -f "$OUT/ipxe/matchbox.ipxe.stage-tmp" "$OUT/ipxe/matchbox.ipxe"
    echo "[stage] Matchbox enabled: ipxe/boot.ipxe asks http://${PXE_LAN_IP}:8080 after ipxe/hosts/"
    matchbox=1
    matchbox_effect="ipxe/boot.ipxe asks Matchbox at http://${PXE_LAN_IP}:8080 after ipxe/hosts/"
    ;;
  *)
    # a wrong value must not stop the stage: dnsmasq waits for it
    matchbox=0
    matchbox_effect="no Matchbox: ipxe/boot.ipxe goes from ipxe/hosts/ to IPXE_CHAIN_URI"
    case "${MATCHBOX_ENABLED:-0}" in
      0|'') ;;
      *) echo "[stage] WARNING: MATCHBOX_ENABLED=${MATCHBOX_ENABLED} is not 0 or 1; Matchbox stays off" >&2
         matchbox_effect="'${MATCHBOX_ENABLED}' was given, which is not 0 or 1; Matchbox stays off" ;;
    esac
    rm -f "$OUT/ipxe/matchbox.ipxe"
    ;;
esac

# The boot menu (optional ui service, sharing dnsmasq's address): boot.ipxe
# chains ipxe/menu.ipxe after Matchbox and before the default. On unless
# UI_MENU=0; the file exists only then, so with the menu off no client asks
# the ui. With the ui not running the request is refused at once, and a ui
# that offers the machine nothing answers 404: both go on to the default.
# Not in the manifest above: written or removed here on every start. The ui
# makes the menu; this file only asks for it, and gives up after 3 s.
MENU_PORT=${UI_PORT:-8082}
case "$MENU_PORT" in
  ''|*[!0-9]*)
    echo "[stage] WARNING: UI_PORT=${MENU_PORT} is not a port number; the boot menu is asked for on 8082" >&2
    MENU_PORT=8082 ;;
esac
case "${UI_MENU:-1}" in
  0)
    menu=0
    menu_effect="no boot menu: ipxe/boot.ipxe goes on to IPXE_CHAIN_URI"
    rm -f "$OUT/ipxe/menu.ipxe"
    ;;
  *)
    # a wrong value must not stop the stage: dnsmasq waits for it
    menu_note=""
    case "${UI_MENU:-1}" in
      1) ;;
      *) echo "[stage] WARNING: UI_MENU=${UI_MENU} is not 0 or 1; the boot menu stays on" >&2
         menu_note=" ('${UI_MENU}' was given, which is not 0 or 1; the boot menu stays on)" ;;
    esac
    cat > "$OUT/ipxe/menu.ipxe.stage-tmp" <<EOF
#!ipxe
# Written by the ipxe-build stage unless UI_MENU=0 (removed when it
# is). Chained by ipxe/boot.ipxe after the per-device script and Matchbox.
# The ui service listens on port ${MENU_PORT} of this boot server and answers with
# the boot menu of this machine; how the menu ends is described in boot.ipxe.
# When the ui gives no script (not running, or nothing to offer this machine),
# this script says so in one line, ends with success and boot.ipxe goes on
# with the default (IPXE_CHAIN_URI); boot.ipxe reads \${menu_choice}, not the
# status, and a failure status would make iPXE print "Could not boot: Error
# 0x00000001" on a healthy boot.
#
# As in ipxe/matchbox.ipxe the answer is run only when it begins like an iPXE
# script ("#!ip", 35.33.105.112 when its first four bytes are read as an IPv4
# address): under BIOS iPXE would run a web page from another server on that
# port as a program. The TFTP log then gets a request for
# ipxe/log/menu-answer-not-a-script.
imgfetch --name menu-answer --timeout 3000 http://\${next-server}:${MENU_PORT}/menu.ipxe?mac=\${netX/mac:hexhyp}&arch=\${buildarch:uristring}&platform=\${platform:uristring} || goto none
imgset --keep menu_head menu-answer || goto not_a_script
iseq \${menu_head:ipv4} 35.33.105.112 || goto not_a_script
clear menu_head
chain --autofree menu-answer && exit ||
exit 1

:none
echo The boot menu service has no menu for this machine (the line above is its answer); the default follows.
exit

:not_a_script
echo Port ${MENU_PORT} of \${next-server} answered with something that is not an iPXE script; not run.
imgfree menu-answer ||
clear menu_head
imgfetch tftp://\${next-server}/ipxe/log/menu-answer-not-a-script ||
exit
EOF
    own "$OUT/ipxe/menu.ipxe.stage-tmp"
    mv -f "$OUT/ipxe/menu.ipxe.stage-tmp" "$OUT/ipxe/menu.ipxe"
    echo "[stage] boot menu enabled: ipxe/boot.ipxe asks http://${PXE_LAN_IP}:${MENU_PORT}/menu.ipxe before the default"
    menu=1
    menu_effect="ipxe/boot.ipxe asks the ui at http://${PXE_LAN_IP}:${MENU_PORT}/menu.ipxe for the boot menu before the default${menu_note}"
    ;;
esac

# Escape the characters that are special in a sed replacement.
esc() { printf '%s' "$1" | sed 's/[&|\\]/\\&/g'; }

# The user-class dnsmasq matches must be the one compiled into the binaries
# (PRODUCT_NAME, read at the top).
[ -n "$PRODUCT_NAME" ] || { echo "[stage] ERROR: the image names no user class (neither IPXE_PRODUCT_NAME in build-info/ipxe/build.json nor build-info/ipxe/product-name)" >&2; exit 1; }

# BIOS clients: the iPXE they are given, and the machines that keep
# undionly.kpxe. A wrong value must not stop the stage (dnsmasq waits for it):
# it is reported and the default is used.
BIOS_FILE=${IPXE_BIOS_FILE:-ipxe.kpxe}
bios_effect="BIOS clients get ipxe/${BIOS_FILE}"
case "$BIOS_FILE" in
  ipxe.kpxe|undionly.kpxe) ;;
  *) echo "[stage] WARNING: IPXE_BIOS_FILE=${BIOS_FILE} is not ipxe.kpxe or undionly.kpxe; using ipxe.kpxe" >&2
     bios_effect="'${BIOS_FILE}' was given, which is not ipxe.kpxe or undionly.kpxe; BIOS clients get ipxe/ipxe.kpxe"
     BIOS_FILE=ipxe.kpxe ;;
esac
: > /tmp/bios-undi-macs
undi_macs='' undi_count=0 undi_ignored=0
for mac in $(printf '%s' "${IPXE_BIOS_UNDI_MACS:-}" | tr ',;' '  '); do
  m=$(printf '%s' "$mac" | tr 'A-F-' 'a-f:')
  if printf '%s' "$m" | grep -qE '^([0-9a-f]{2}:){5}[0-9a-f]{2}$'; then
    echo "dhcp-mac=set:biosundi,$m" >> /tmp/bios-undi-macs
    undi_macs="${undi_macs:+$undi_macs }$m"
    undi_count=$((undi_count + 1))
  else
    echo "[stage] WARNING: IPXE_BIOS_UNDI_MACS: '$mac' is not a MAC address; ignored" >&2
    undi_ignored=$((undi_ignored + 1))
  fi
done
undi_effect="$undi_count BIOS machines get ipxe/undionly.kpxe"
[ "$undi_ignored" -eq 0 ] || undi_effect="$undi_effect; $undi_ignored entries are not MAC addresses and were ignored"

# build-info/ipxe/settings.json: the settings of this start, after the
# defaults and checks above (README.md of the repository, "Build and settings
# records"). Not in the manifest: written here, not shipped, and replaced at
# every start. In a subshell and guarded, so it never stops the stage (dnsmasq
# waits for it).
write_records() (
  # shellcheck source=build-info/record.sh
  . /record.sh
  RECORD_OWNER="${PUID:-500}:${PGID:-500}"
  record_begin ipxe
  record_setting PXE_LAN_IP "$PXE_LAN_IP" ""
  record_setting LAN_GATEWAY "$LAN_GATEWAY" ""
  record_setting LAN_NETMASK "$LAN_NETMASK" ""
  record_setting IPXE_CHAIN_URI "$IPXE_CHAIN_URI" "" "$chain_effect"
  record_setting MATCHBOX_ENABLED "$matchbox" 0 "$matchbox_effect"
  record_setting UI_MENU "$menu" 1 "$menu_effect"
  record_setting UI_PORT "$MENU_PORT" 8082 "the port the boot menu is asked for on; not used with UI_MENU=0"
  record_setting IPXE_BIOS_FILE "$BIOS_FILE" ipxe.kpxe "$bios_effect"
  record_setting IPXE_BIOS_UNDI_MACS "$undi_macs" "" "$undi_effect"
  record_setting PUID "${PUID:-500}" 500
  record_setting PGID "${PGID:-500}" 500
  record_write_settings "$OUT/build-info/ipxe"
)
write_records || echo "[stage] could not write the records in $OUT/build-info/ipxe" >&2

sed \
  -e "s|@LAN_GATEWAY@|$(esc "$LAN_GATEWAY")|g" \
  -e "s|@LAN_NETMASK@|$(esc "$LAN_NETMASK")|g" \
  -e "s|@PXE_LAN_IP@|$(esc "$PXE_LAN_IP")|g" \
  -e "s|@IPXE_CHAIN_URI@|$(esc "$IPXE_CHAIN_URI")|g" \
  -e "s|@IPXE_PRODUCT_NAME@|$(esc "$PRODUCT_NAME")|g" \
  -e "s|@IPXE_BIOS_FILE@|$BIOS_FILE|g" \
  -e '/^#@BIOS_UNDI_MACS@$/{r /tmp/bios-undi-macs' -e 'd;}' \
  /assets/dnsmasq.conf > "$CONF/dnsmasq.conf.stage-tmp"

if grep -v '^#' "$CONF/dnsmasq.conf.stage-tmp" | grep -n '@[A-Z_]*@'; then
  echo "[stage] ERROR: unresolved placeholder in dnsmasq.conf (see above)" >&2
  exit 1
fi
mv -f "$CONF/dnsmasq.conf.stage-tmp" "$CONF/dnsmasq.conf"

echo "[stage] BIOS clients get ipxe/${BIOS_FILE}; ipxe/undionly.kpxe for: $(sed 's/^dhcp-mac=set:biosundi,//' /tmp/bios-undi-macs | tr '\n' ' ')"
echo "[stage] done; default chain target: ${IPXE_CHAIN_URI}"
