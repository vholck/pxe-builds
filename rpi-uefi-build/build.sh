#!/bin/bash
# Builds the Raspberry Pi UEFI firmware (EDK2) for Pi 3, Pi 4 and/or Pi 5 and
# collects everything one Pi needs to boot it over TFTP. Pi 3 and Pi 4 are built
# from the pftf project's sources in /build, the Pi 5 from its own EDK2 port in
# /build5 (see the Dockerfile).
#
# Output:
#   /out/generic-<model>/   complete boot tree for that model (RPI_EFI.fd, Pi
#                           firmware, device trees, config.txt). This is exactly
#                           what goes into a per-device <serial>/ TFTP directory.
#   /out/generic-<model>.record.json
#                           that model's part of the build record
#   /out/build-info/rpi-uefi/build.json
#                           the build record of every model built
#   /out/tftp/<serial>/     only when SERIAL is set: a copy for that one Pi.
#
# The firmware is generic: nothing device-specific is compiled in.
set -eu

# ── settings ─────────────────────────────────────────────────────────────────
# Defaults of the build environment, so the image also runs without the
# compose file. Not build settings: those have no default here.
MODELS="${MODEL:-rpi3 rpi4 rpi5}"
: "${RPI_FIRMWARE_URL:=https://github.com/raspberrypi/firmware}"
: "${FORCE_UEFI_REBUILD:=0}"
# Build settings, with the values of build.env (docker run -e in CI, the
# environment of docker-compose.yml locally); the build stops when one is not
# given. Their meaning is described in build.env:
#   RPI_FIRMWARE_REF     Raspberry Pi firmware commit of start*.elf/fixup*.dat,
#                        the device trees and the overlays (the same as under U-Boot)
#   UEFI_BUILD_TYPE      warn | release | debug
#   UEFI_BOOT_TIMEOUT    seconds the boot prompt is shown (settings menu
#                        defaults matter: settings changed in the menu may not
#                        survive a reboot when the firmware is loaded over TFTP)
#   UEFI_SYSTEM_TABLE    every Pi: acpi | both | devicetree | upstream (upstream
#                        keeps each model's default: Pi 3 both, Pi 4 and Pi 5
#                        acpi). One setting for all families (design rule R4,
#                        README.md; it replaced UEFI_RPI5_SYSTEM_TABLE)
#   UEFI_DT              every Pi: the device tree the Pi firmware loads and
#                        EDK2 hands to the OS: firmware | upstream (the upstream
#                        Linux trees of dts/ under the names the firmware asks
#                        for; boards without one, the Compute Modules and the
#                        Pi 500, always get Raspberry Pi's). It replaced
#                        UEFI_RPI5_DT, Pi 5 only (design rule R4, README.md)
#   RPI5_FAN, RPI5_FAN_START_TEMP, RPI5_FAN_MAX_TEMP, RPI5_FAN_OS_PERCENT
#                        the Pi 5's fan: ramp | on | firmware, degrees C, percent
#   UEFI_RAM_LIMIT_3GB   Pi 4 only: 1 limits RAM to 3 GB (upstream), 0 uses all
#   UEFI_IPV6            1 = the IPv6 network stack and its two boot options
#                        (upstream); 0 = IPv4 only, nothing waits for them
#   UEFI_HDMI_MODE       <group>:<mode> (config.txt hdmi_group / hdmi_mode);
#                        empty = the Pi chooses
#   CONSOLE_MAIN         main console of the OS (design rule R2): EDK2's
#                        ConsolePrefDxe removes stdout-path and the SPCR table
#                        when a display is present and its preference is
#                        "graphical". auto = graphical (upstream); serial = both
#                        are always kept, serial main and the display second
# shellcheck source=build-info/settings.sh
. /settings.sh
require_settings RPI_FIRMWARE_REF UEFI_BUILD_TYPE UEFI_BOOT_TIMEOUT \
  UEFI_SYSTEM_TABLE UEFI_DT RPI5_FAN RPI5_FAN_START_TEMP RPI5_FAN_MAX_TEMP RPI5_FAN_OS_PERCENT \
  UEFI_RAM_LIMIT_3GB UEFI_IPV6 UEFI_HDMI_MODE CONSOLE_MAIN

# SOURCE_DATE_EPOCH (optional, seconds since 1970; CI passes the commit time):
# the time that EDK2 and Trusted Firmware-A have compiled in, in
# place of the time of the build, so that two builds of the same sources give
# the same files. Without it, or empty, each takes the current time.
if [ -z "${SOURCE_DATE_EPOCH:-}" ]; then
  unset SOURCE_DATE_EPOCH
else
  case "$SOURCE_DATE_EPOCH" in
    *[!0-9]*) echo "[rpi-uefi-build] ERROR: SOURCE_DATE_EPOCH must be a number of seconds since 1970 (got '${SOURCE_DATE_EPOCH}')" >&2; exit 1 ;;
  esac
  export SOURCE_DATE_EPOCH
fi

# Source tree of the model being built; set by build_model.
SRC=/build
log() { echo "[rpi-uefi-build] $*"; }
die() { echo "[rpi-uefi-build] ERROR: $*" >&2; exit 1; }

# ── build record ─────────────────────────────────────────────────────────────
# build-info/rpi-uefi/build.json (README.md of the repository, "Build and
# settings records"). Each model's components are written with its build, to
# /out/generic-<model>.record.json (beside the tree, not in it: the tree is
# copied whole into a Pi's <serial>/ directory), so a model skipped because it
# is already built is still in the record; the end of this script joins them
# into /out/build-info/rpi-uefi/build.json. built_by comes from BUILT_BY_* in
# the environment.
# shellcheck source=build-info/record.sh
. /record.sh

# git_component NAME MODEL DIR [ARG...]: a component from the git checkout DIR:
# its origin, the tag when HEAD is exactly one, and the commit.
git_component() {
  local name=$1 model=$2 dir=$3 url tag
  shift 3
  url=$(git -C "$dir" remote get-url origin 2>/dev/null || true)
  tag=$(git -C "$dir" describe --tags --exact-match 2>/dev/null || true)
  record_component "$name" for="$model" source="${url%.git}" version="$tag" \
    commit="$(git -C "$dir" rev-parse HEAD)" "$@"
}

# firmware_ref REF: "commit=REF" for a full commit id, else "version=REF".
firmware_ref() {
  if printf '%s' "$1" | grep -Eqx '[0-9a-f]{40}'; then echo "commit=$1"; else echo "version=$1"; fi
}

# record_epoch: SOURCE_DATE_EPOCH, when it is given, as an option of the
# component added last.
record_epoch() {
  [ -z "${SOURCE_DATE_EPOCH:-}" ] || record_option SOURCE_DATE_EPOCH "$SOURCE_DATE_EPOCH"
}

# record_flags FLAG...: the -D and --pcd arguments of the EDK2 build as options.
record_flags() {
  while [ $# -gt 0 ]; do
    case "$1" in
      -D|--pcd) record_option "${2%%=*}" "${2#*=}"; shift 2 ;;
      *) shift ;;
    esac
  done
}

# record_defines FILE...: iPXE's config/local/ headers as options: "#define X V"
# is X = V, "#define X" is X = defined, "#undef X" is X = undefined (a later
# line for the same name replaces an earlier one).
record_defines() {
  local name value
  while IFS="$(printf '\t')" read -r name value; do
    record_option "$name" "$value"
  done < <(cat "$@" 2>/dev/null | awk '
    $1 == "#define" { v = $3; for (i = 4; i <= NF; i++) v = v " " $i; if (v == "") v = "defined"; set($2, v) }
    $1 == "#undef" { set($2, "undefined") }
    function set(n, v) { if (!(n in val)) order[++count] = n; val[n] = v }
    END { for (i = 1; i <= count; i++) printf "%s\t%s\n", order[i], val[order[i]] }')
}

case "$UEFI_BUILD_TYPE" in release|warn|debug) ;; *) die "UEFI_BUILD_TYPE must be release, warn or debug (got '$UEFI_BUILD_TYPE')" ;; esac
# SystemTableMode value for a setting; empty = keep the model's default
system_table_mode() {
  case "$2" in
    upstream) echo "" ;;
    acpi) echo 0 ;;
    both) echo 1 ;;
    devicetree) echo 2 ;;
    *) die "$1 must be acpi, both, devicetree or upstream (got '$2')" ;;
  esac
}
system_table_mode UEFI_SYSTEM_TABLE "$UEFI_SYSTEM_TABLE" >/dev/null
[ -z "${UEFI_RPI5_SYSTEM_TABLE:-}" ] || die "UEFI_RPI5_SYSTEM_TABLE was replaced by UEFI_SYSTEM_TABLE, which applies to every Pi"
[ -z "${UEFI_RPI5_DT:-}" ] || die "UEFI_RPI5_DT was replaced by UEFI_DT, which applies to every Pi (same values and default)"
case "$UEFI_DT" in upstream|firmware) ;; *) die "UEFI_DT must be upstream or firmware (got '$UEFI_DT')" ;; esac
# The Pi 5's fan (patches/rpi5/0006): the driver's mode number
case "$RPI5_FAN" in firmware) FAN_MODE=0 ;; on) FAN_MODE=1 ;; ramp) FAN_MODE=2 ;; *) die "RPI5_FAN must be ramp, on or firmware (got '$RPI5_FAN')" ;; esac
printf '%s\n%s\n' "$RPI5_FAN_START_TEMP" "$RPI5_FAN_MAX_TEMP" | grep -Evq '^[0-9]+$' && die "RPI5_FAN_START_TEMP and RPI5_FAN_MAX_TEMP must be whole degrees C (got '$RPI5_FAN_START_TEMP' and '$RPI5_FAN_MAX_TEMP')"
[ "$RPI5_FAN_MAX_TEMP" -ge "$RPI5_FAN_START_TEMP" ] || die "RPI5_FAN_MAX_TEMP ($RPI5_FAN_MAX_TEMP) is below RPI5_FAN_START_TEMP ($RPI5_FAN_START_TEMP)"
printf '%s' "$RPI5_FAN_OS_PERCENT" | grep -Eq '^[0-9]+$' && [ "$RPI5_FAN_OS_PERCENT" -le 100 ] || die "RPI5_FAN_OS_PERCENT must be a whole number from 0 to 100 (got '$RPI5_FAN_OS_PERCENT')"
printf '%s' "$UEFI_BOOT_TIMEOUT" | grep -Eq '^[0-9]+$' || die "UEFI_BOOT_TIMEOUT must be a number of seconds"
case "$UEFI_RAM_LIMIT_3GB" in 0|1) ;; *) die "UEFI_RAM_LIMIT_3GB must be 0 or 1" ;; esac
case "$UEFI_IPV6" in 0|1) ;; *) die "UEFI_IPV6 must be 0 or 1" ;; esac
case "$CONSOLE_MAIN" in auto|serial) ;; *) die "CONSOLE_MAIN must be auto or serial (got '$CONSOLE_MAIN')" ;; esac
HDMI_LINES=""
if [ -n "$UEFI_HDMI_MODE" ]; then
  printf '%s' "$UEFI_HDMI_MODE" | grep -Eq '^[12]:[0-9]{1,3}$' || die "UEFI_HDMI_MODE must be <group>:<mode>, e.g. 1:4 (got '$UEFI_HDMI_MODE')"
  HDMI_LINES="hdmi_group=${UEFI_HDMI_MODE%%:*}
hdmi_mode=${UEFI_HDMI_MODE##*:}"
fi

if [ -n "${SERIAL:-}" ]; then
  printf '%s' "$SERIAL" | grep -Eq '^[0-9a-f]{8}$' || die "SERIAL must be 8 lower-case hex digits, e.g. a1b2c3d4 (got '${SERIAL}')"
  # shellcheck disable=SC2086  # word splitting of the model list is intended
  set -- $MODELS
  [ "$#" -eq 1 ] || die "SERIAL=${SERIAL} requires exactly one MODEL (got '${MODELS}')"
fi

PFTF_COMMIT=$(git -C /build rev-parse HEAD)
RPI5_UEFI_COMMIT=$(git -C /build5 rev-parse HEAD)
# Trusted Firmware-A of the Pi 5 image: the tag pinned by RPI5_TFA_TAG (see the
# Dockerfile), or the rpi5-uefi submodule when that is empty
RPI5_TFA=$(cd /build5/arm-trusted-firmware && echo "$(git describe --tags --exact-match 2>/dev/null || echo submodule) $(git rev-parse HEAD)")
# Trusted Firmware-A of the Pi 3 and Pi 4 images: the same pinned tag, built
# here in place of the ports' prebuilt files (Pi 3: BL1 and FIP, Pi 4: BL31);
# absent (empty RPI5_TFA_TAG) = the prebuilt ones
PFTF_TFA=
if [ -d /build/arm-trusted-firmware ]; then
  PFTF_TFA=$(cd /build/arm-trusted-firmware && echo "$(git describe --tags --exact-match 2>/dev/null || echo untagged) $(git rev-parse HEAD)")
fi
# Trusted Firmware-A patches for every Pi (tfa/patches at the repository root)
TFA_PATCHES=$(cd /patches/tfa 2>/dev/null && ls ./*.patch 2>/dev/null | sed 's|^\./||' | tr '\n' ' ')
# iPXE commit of the Ethernet drivers the Dockerfile built (ipxe-usbnic.efi for
# the Pi 3, ipxe-rp1gem.efi for the Pi 5)
IPXE_COMMIT=$(git -C /ipxe rev-parse HEAD 2>/dev/null || echo none)
# devicetree-rebasing tag and commit the upstream device trees come from (see
# the Dockerfile)
UPSTREAM_DTS=$(cd /rpi-dts && echo "$(git describe --tags --exact-match 2>/dev/null || echo untagged) $(git rev-parse HEAD)")

# Change the default of one firmware setting (a "DynamicHii" PCD line in the .dsc):
#   <Guid>.<Pcd>|L"<Name>"|<VarGuid>|0x0|<default>
# Fails unless exactly one such line exists, so an upstream rename is noticed.
set_default() {
  local dsc=$1 name=$2 value=$3 pattern count
  pattern="(\\|L\"${name}\"\\|[A-Za-z0-9_]+\\|0x0\\|)[0-9]+[[:space:]]*\$"
  count=$(grep -cE "$pattern" "$dsc" || true)
  [ "$count" = "1" ] || die "expected exactly one '${name}' setting in $(basename "$dsc"), found ${count}; upstream changed"
  sed -i -E "s/${pattern}/\\1${value}/" "$dsc"
  grep -qE "\\|L\"${name}\"\\|[A-Za-z0-9_]+\\|0x0\\|${value}\$" "$dsc" || die "failed to set '${name}' in $(basename "$dsc")"
  log "setting default ${name}=${value}"
  record_option "${name}" "${value}"
}

# Value of a gRaspberryPiTokenSpaceGuid PCD (e.g. PcdFdtBaseAddress) as a number:
# the platform's .dsc when it sets one, otherwise the default in RaspberryPi.dec.
fdt_pcd() {
  local dsc=$1 name=$2 value
  local dec="$SRC/edk2-platforms/Platform/RaspberryPi/RaspberryPi.dec"
  local pattern="^[[:space:]]*gRaspberryPiTokenSpaceGuid\\.${name}\\|(0x[0-9A-Fa-f]+|[0-9]+).*"
  value=$(sed -n -E "s/${pattern}/\\1/p" "$dsc" | tail -n 1)
  [ -n "$value" ] || value=$(sed -n -E "s/${pattern}/\\1/p" "$dec" | tail -n 1)
  [ -n "$value" ] || die "${name} not found in $(basename "$dsc") or RaspberryPi.dec; upstream changed"
  echo $((value))
}

# Default console preference of EmbeddedPkg's ConsolePrefDxe (used by every Pi
# platform): the value it takes when its variable is missing, which is always
# the case for a firmware loaded over TFTP. Its two default assignments are set,
# idempotently, since the edk2 tree is shared by the models of one source.
console_pref_default() {
  local c="$SRC/edk2/EmbeddedPkg/Drivers/ConsolePrefDxe/ConsolePrefDxe.c" value pattern
  case "$CONSOLE_MAIN" in auto) value=GRAPHICAL ;; serial) value=SERIAL ;; esac
  pattern='(ConsolePref\.Console[[:space:]]*=[[:space:]]*)CONSOLE_PREF_(GRAPHICAL|SERIAL);'
  [ "$(grep -cE "$pattern" "$c" || true)" = 2 ] || die "expected two default assignments in ConsolePrefDxe.c; upstream changed"
  sed -i -E "s/${pattern}/\\1CONSOLE_PREF_${value};/" "$c"
  [ "$(grep -cE "ConsolePref\\.Console[[:space:]]*=[[:space:]]*CONSOLE_PREF_${value};" "$c")" = 2 ] || die "failed to set the ConsolePrefDxe default"
  log "console preference default ${value} (CONSOLE_MAIN=${CONSOLE_MAIN})"
  record_option "ConsolePrefDxe default" "CONSOLE_PREF_${value}"
}

# Apply the patch files for one model. A patch that is already applied is
# skipped; one that neither applies nor is already applied fails the build.
# Both kinds are in effect and are recorded, by their path below patches/.
# EDK2 goes first so that the platform's component is the last one added: the
# build options recorded after this belong to it. (Two separate trees; the
# order does not change the result.)
apply_patches() {
  local model=$1 p
  # Patches to EDK2 itself (patches/edk2), for every model: the Pi 3 and Pi 4
  # share one EDK2 checkout, the Pi 5 port has its own.
  git_component "EDK2" "$model" "$SRC/edk2"
  for p in /patches/edk2/*.patch; do
    [ -f "$p" ] || continue
    if git -C "$SRC/edk2" apply --check "$p" 2>/dev/null; then
      git -C "$SRC/edk2" apply "$p"
      log "applied $(basename "$p") (edk2)"
    elif git -C "$SRC/edk2" apply --reverse --check "$p" 2>/dev/null; then
      log "already applied: $(basename "$p") (edk2)"
    else
      die "patch $(basename "$p") does not apply to edk2; upstream changed"
    fi
    record_patch "${p#/patches/}"
  done
  git_component "EDK2 platforms" "$model" "$SRC/edk2-platforms" built="$(record_now)"
  for p in /patches/common/*.patch "/patches/${model}"/*.patch; do
    [ -f "$p" ] || continue
    if git -C "$SRC/edk2-platforms" apply --check "$p" 2>/dev/null; then
      git -C "$SRC/edk2-platforms" apply "$p"
      log "applied $(basename "$p")"
    elif git -C "$SRC/edk2-platforms" apply --reverse --check "$p" 2>/dev/null; then
      log "already applied: $(basename "$p")"
    else
      die "patch $(basename "$p") does not apply to edk2-platforms; upstream changed"
    fi
    record_patch "${p#/patches/}"
  done
}

# The config.txt that a pinned source ships for its port, as the base of ours:
# without CR, comments and blank lines, and without the lines this script decides
# itself. device_tree_address/_end come from the PCDs (see build_model; pftf/RPi4
# writes 0x400000 as the Pi 4's end, which matches EDK2 only with patch
# rpi4/0002 setting PcdFdtSize to 128 KB). hdmi_force_hotplug is never set.
upstream_config() {
  local file=$1 out
  [ -s "$file" ] || die "$file is missing; upstream changed"
  out=$(tr -d '\r' < "$file" | sed -E -e 's/[[:space:]]*#.*$//' -e '/^[[:space:]]*$/d' \
        -e '/^(device_tree_address|device_tree_end|hdmi_force_hotplug)=/d')
  printf '%s\n' "$out" | grep -qx 'armstub=RPI_EFI.fd' || die "$file has no armstub=RPI_EFI.fd line; upstream changed"
  printf '%s' "$out"
}

fetch() {
  # temp name first, so an interrupted transfer is never taken for a complete file
  local url=$1 dest=$2
  curl -fsSL "$url" -o "$dest.part"
  mv "$dest.part" "$dest"
}

build_model() {
  local model=$1 dsc_dir blobs dtbs dtbos config src_commit ipxe_driver="" ipxe_target="" port
  # system table setting of this model; upstream_dt=1: build the upstream trees
  local table=$UEFI_SYSTEM_TABLE table_mode upstream_dt=0
  [ "$UEFI_DT" != upstream ] || upstream_dt=1
  # With UEFI_DT=upstream: upstream_dtbs = <file the Pi firmware asks
  # for>=<upstream board tree built from dts/> for each board that has one;
  # rpi_overlays = the overlays of config.txt written for Raspberry Pi's trees
  # (their targets are labels upstream's trees do not have), left out then.
  local upstream_dtbs rpi_overlays
  SRC=/build
  src_commit=$PFTF_COMMIT
  # name of the port repository's component in the record
  port="pftf/RPi4"
  # No hdmi_force_hotplug (as under U-Boot and on the Pi 5): with it the firmware
  # creates a framebuffer even with no display, so ConsolePrefDxe always sees a
  # display and drops the serial console (CONSOLE_MAIN=auto). Without it a
  # connected display still works (Pi 4 with an HDMI capture device, 2026-11-22;
  # the capture device counts as a display only while it is streaming).
  case "$model" in
    rpi3)
      dsc_dir=RPi3
      ipxe_driver=$SRC/ipxe-usbnic.efi
      ipxe_target=smsc95xx--lan78xx.efidrv
      blobs="start.elf fixup.dat"
      dtbs="bcm2710-rpi-3-b.dtb bcm2710-rpi-3-b-plus.dtb bcm2710-rpi-cm3.dtb"
      # vc4-kms-v3d: as under U-Boot (rpi-uboot-build). Without it Raspberry
      # Pi's kernel has only the firmware's framebuffer (bcm2708_fb, no DRM
      # device) and draws red and blue swapped on it, because a kernel started
      # through iPXE does not get the firmware's bcm2708_fb.fbswap=1 argument
      # (Pi 3B under this firmware, Raspberry Pi OS 6.18, 2026-11-29). The
      # Pi 4 gets its KMS driver from the port's upstream-pi4 overlay.
      dtbos="miniuart-bt.dtbo vc4-kms-v3d.dtbo"
      upstream_dtbs="bcm2710-rpi-3-b.dtb=bcm2837-rpi-3-b bcm2710-rpi-3-b-plus.dtb=bcm2837-rpi-3-b-plus"
      rpi_overlays="miniuart-bt vc4-kms-v3d"
      # Written here: the pinned source (pftf/RPi4) ships no Pi 3 config.txt.
      # pftf/RPi3's file (not pinned) differs: disable_commandline_tags=2 and no
      # miniuart-bt; ours keeps the PL011 on the GPIO header as on the Pi 4.
      config='arm_64bit=1
enable_uart=1
uart_2ndstage=1
armstub=RPI_EFI.fd
disable_commandline_tags=1
disable_overscan=1
dtoverlay=miniuart-bt
dtoverlay=vc4-kms-v3d'
      ;;
    rpi4)
      dsc_dir=RPi4
      blobs="start4.elf fixup4.dat"
      dtbs="bcm2711-rpi-4-b.dtb bcm2711-rpi-cm4.dtb bcm2711-rpi-400.dtb"
      dtbos="miniuart-bt.dtbo upstream-pi4.dtbo"
      upstream_dtbs="bcm2711-rpi-4-b.dtb=bcm2711-rpi-4-b bcm2711-rpi-400.dtb=bcm2711-rpi-400"
      rpi_overlays="miniuart-bt upstream-pi4"
      # pftf/RPi4's own config.txt of the pinned source, unchanged apart from
      # the lines upstream_config replaces.
      config=$(upstream_config "$SRC/config.txt")
      ;;
    rpi5)
      SRC=/build5
      src_commit=$RPI5_UEFI_COMMIT
      port="rpi5-uefi"
      dsc_dir=RPi5
      ipxe_driver=$SRC/ipxe-rp1gem.efi
      ipxe_target=rp1gem.efidrv
      # The Pi 5 has no start.elf: its bootloader loads config.txt, the device
      # tree and the firmware by itself.
      blobs=""
      # The board families the EDK2 port knows. A bootloader asks for the file
      # of its own board; a D0 board asks for the bcm2712d0 one first.
      dtbs="bcm2712-rpi-5-b.dtb bcm2712d0-rpi-5-b.dtb bcm2712-d-rpi-5-b.dtb bcm2712-rpi-500.dtb bcm2712-rpi-cm5-cm5io.dtb bcm2712-rpi-cm5-cm4io.dtb bcm2712-rpi-cm5l-cm5io.dtb bcm2712-rpi-cm5l-cm4io.dtb"
      dtbos="bcm2712d0.dtbo"
      # A D0 board asks for bcm2712d0-rpi-5-b.dtb first: the D0 tree too.
      upstream_dtbs="bcm2712-rpi-5-b.dtb=bcm2712-rpi-5-b bcm2712-d-rpi-5-b.dtb=bcm2712-d-rpi-5-b bcm2712d0-rpi-5-b.dtb=bcm2712-d-rpi-5-b"
      rpi_overlays="vc4-kms-v3d-pi5"
      # The EDK2 port's own config.txt of the pinned source, plus enable_uart=1:
      # it makes the Pi firmware name the UART on GPIO 14/15 "serial0" in the
      # device tree; patches/rpi5/0002 puts a console there only then. Without
      # the line the two pins are left alone.
      config=$(upstream_config "$SRC/config.txt")
      printf '%s\n' "$config" | grep -qx 'enable_uart=1' || config=$(printf '%s\nenable_uart=1' "$config")
      # vc4-kms-v3d-pi5: as under U-Boot (rpi-uboot-build). Without it
      # Raspberry Pi's kernel has no KMS display on Raspberry Pi's tree, only
      # the firmware's framebuffer (BCM2708 FB, no DRM device; Raspberry Pi OS
      # 6.18 under this firmware, 2026-12-01). Not with the upstream trees
      # (UEFI_DT=upstream, below): the overlay is written for Raspberry Pi's.
      dtbos="$dtbos vc4-kms-v3d-pi5.dtbo"
      config=$(printf '%s\ndtoverlay=vc4-kms-v3d-pi5' "$config")
      ;;
    *) die "MODEL must be rpi3, rpi4 and/or rpi5 (got '${model}')" ;;
  esac
  # UEFI_DT=upstream: the overlays written for Raspberry Pi's trees are left
  # out (files and config.txt lines), on every board of the model: the Pi
  # firmware cannot apply them to an upstream tree, which has the KMS display
  # nodes already and expects the UART on GPIO 14 and 15 that the firmware
  # sets up without miniuart-bt (Pi 3, Pi 4: the mini UART, which EDK2 finds
  # by the pin function). A board that keeps Raspberry Pi's tree (Compute
  # Module, Pi 500) then runs without them too.
  if [ "$upstream_dt" = 1 ]; then
    local o kept=""
    for o in $dtbos; do
      case " $rpi_overlays " in *" ${o%.dtbo} "*) ;; *) kept="${kept:+$kept }$o" ;; esac
    done
    dtbos=$kept
    for o in $rpi_overlays; do
      printf '%s\n' "$config" | grep -qx "dtoverlay=$o" || die "${model}: config.txt has no dtoverlay=$o line; upstream changed"
      config=$(printf '%s\n' "$config" | grep -vx "dtoverlay=$o")
    done
    log "${model}: overlays for Raspberry Pi's trees left out (UEFI_DT=upstream): ${rpi_overlays}"
  fi

  local generic="/out/generic-${model}" info fingerprint
  info="${generic}/${model}-uefi.txt"
  # Everything that changes the result. The build is redone when any of it changes.
  fingerprint=$( {
    echo "$src_commit $IPXE_COMMIT $RPI_FIRMWARE_REF"
    echo "SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-}"
    # the Pi 5's Trusted Firmware-A, pinned apart from src_commit
    [ "$model" != rpi5 ] || echo "$RPI5_TFA"
    [ "$model" != rpi5 ] || echo "$RPI5_FAN $RPI5_FAN_START_TEMP $RPI5_FAN_MAX_TEMP $RPI5_FAN_OS_PERCENT"
    # the Pi 3's and Pi 4's, built in place of the port's prebuilt ones
    [ "$model" = rpi5 ] || echo "$PFTF_TFA"
    cat /patches/tfa/*.patch 2>/dev/null
    echo "$UEFI_BUILD_TYPE $UEFI_BOOT_TIMEOUT $table $UEFI_RAM_LIMIT_3GB $UEFI_HDMI_MODE $UEFI_IPV6 $CONSOLE_MAIN"
    # the upstream device trees and their sources
    [ "$upstream_dt" = 0 ] || { echo "$UPSTREAM_DTS"; cat /dts/*; }
    # the embedded iPXE driver (its build options live in the Dockerfile)
    [ -z "$ipxe_driver" ] || [ ! -f "$ipxe_driver" ] || sha256sum < "$ipxe_driver"
    cat "$0" /patches/common/*.patch /patches/edk2/*.patch "/patches/${model}"/*.patch "/patches/${model}-tfa"/*.patch /patches/ipxe/*.patch 2>/dev/null
  } | sha256sum | cut -d' ' -f1 )

  # The info file is written last, so it also marks a build as complete. The
  # record file is written just before it; a build without one is redone.
  local record="${generic}.record.json"
  if [ "$FORCE_UEFI_REBUILD" != "1" ] && [ -f "$generic/RPI_EFI.fd" ] && [ -f "$record" ] && \
     grep -qx "fingerprint=${fingerprint}" "$info" 2>/dev/null; then
    log "${model}: already built with these settings; skipping (FORCE_UEFI_REBUILD=1 to rebuild)"
    return
  fi
  rm -rf "$generic" "$record"
  mkdir -p "$generic/overlays"
  # The model's components, in the order they are added below: the port
  # repository and the binaries it carries, EDK2 and the platform with their
  # patches (apply_patches) and the platform's build options, Trusted
  # Firmware-A, the iPXE driver, the Raspberry Pi firmware, the device trees.
  record_begin rpi-uefi
  git_component "$port" "$model" "$SRC"
  git_component "EDK2 non-OSI" "$model" "$SRC/edk2-non-osi"
  if [ "$model" != rpi5 ] && [ -z "$PFTF_TFA" ]; then
    record_option "Trusted Firmware-A" "prebuilt, from this repository"
  fi

  # ── sources: pristine platform files, then patches and settings ────────────
  git -C "$SRC/edk2-platforms" checkout -- Platform/RaspberryPi
  # patches/rpi3 and patches/rpi5 embed this driver; the EDK2 build fails late
  # and unclearly without it
  if [ -n "$ipxe_driver" ]; then [ -s "$ipxe_driver" ] || die "${model}: $ipxe_driver is missing (built by the Dockerfile)"; fi
  apply_patches "$model"
  local dsc="$SRC/edk2-platforms/Platform/RaspberryPi/${dsc_dir}/${dsc_dir}.dsc"
  set_default "$dsc" Timeout "$UEFI_BOOT_TIMEOUT"
  table_mode=$(system_table_mode "system table" "$table")
  [ -z "$table_mode" ] || set_default "$dsc" SystemTableMode "$table_mode"
  [ "$model" != "rpi4" ] || set_default "$dsc" RamLimitTo3GB "$UEFI_RAM_LIMIT_3GB"
  # The Pi 5's fan: RPI5_FAN, its two temperatures and the hand-over speed become the DEFINE lines of
  # the fan driver (patches/rpi5/0006).
  if [ "$model" = rpi5 ]; then
    local fan_inf="$SRC/edk2-platforms/Platform/RaspberryPi/RPi5/Drivers/Rp1FanDxe/Rp1FanDxe.inf" fan_def
    for fan_def in "RPI5_FAN_MODE=$FAN_MODE" "RPI5_FAN_START_TEMP=$RPI5_FAN_START_TEMP" "RPI5_FAN_MAX_TEMP=$RPI5_FAN_MAX_TEMP" "RPI5_FAN_OS_PERCENT=$RPI5_FAN_OS_PERCENT"; do
      [ "$(grep -cE "^  DEFINE ${fan_def%%=*} += [0-9]+\$" "$fan_inf")" = 1 ] || die "expected one 'DEFINE ${fan_def%%=*}' line in Rp1FanDxe.inf (patches/rpi5/0006)"
      sed -i -E "s/^(  DEFINE ${fan_def%%=*} += )[0-9]+\$/\\1${fan_def#*=}/" "$fan_inf"
    done
    log "rpi5: fan ${RPI5_FAN}$([ "$RPI5_FAN" != ramp ] || echo " (off below ${RPI5_FAN_START_TEMP} C, full speed at ${RPI5_FAN_MAX_TEMP} C, ${RPI5_FAN_OS_PERCENT} % for the operating system)")"
    record_option RPI5_FAN "$RPI5_FAN"
    if [ "$RPI5_FAN" = ramp ]; then
      record_option RPI5_FAN_START_TEMP "$RPI5_FAN_START_TEMP"
      record_option RPI5_FAN_MAX_TEMP "$RPI5_FAN_MAX_TEMP"
      record_option RPI5_FAN_OS_PERCENT "$RPI5_FAN_OS_PERCENT"
    fi
  fi
  # The Pi 3 platform has no ConsolePrefDxe: nothing removes stdout-path or SPCR
  # there, so its serial console is always described (as CONSOLE_MAIN=serial).
  if grep -q 'EmbeddedPkg/Drivers/ConsolePrefDxe/ConsolePrefDxe.inf' "$dsc"; then
    console_pref_default
  else
    log "${model}: ${dsc_dir}.dsc has no ConsolePrefDxe; the serial console is always kept (CONSOLE_MAIN=${CONSOLE_MAIN} has no effect)"
  fi
  # Where the Pi firmware puts the device tree (config.txt device_tree_address
  # and _end) must be where EDK2 looks for it: PcdFdtBaseAddress and PcdFdtSize
  # of the source being built (the platform's .dsc, else RaspberryPi.dec).
  # Taken from the source, not written here: upstream moved the Pi 4's tree from
  # 0x1f0000 to 0x3e0000 when its firmware image grew (edk2-platforms 991b802e8f,
  # 2024-09), and a stale address here leaves the OS without a device tree
  # ("No devicetree passed via config.txt"; seen 2026-11-22).
  local fdt_base fdt_size
  fdt_base=$(fdt_pcd "$dsc" PcdFdtBaseAddress)
  fdt_size=$(fdt_pcd "$dsc" PcdFdtSize)
  config=$(printf '%s\ndevice_tree_address=0x%x\ndevice_tree_end=0x%x' "$config" "$fdt_base" $((fdt_base + fdt_size)))
  log "${model}: device tree at 0x$(printf '%x' "$fdt_base"), up to 0x$(printf '%x' $((fdt_size))) bytes"

  # ── build ──────────────────────────────────────────────────────────────────
  export WORKSPACE=$SRC
  export PACKAGES_PATH=$SRC/edk2:$SRC/edk2-platforms:$SRC/edk2-non-osi
  export PYTHON_COMMAND=python3
  export EDK_TOOLS_PATH=$SRC/edk2/BaseTools
  export CONF_PATH=$SRC/Conf
  mkdir -p "$CONF_PATH"
  # EDK2 renamed its GCC toolchain tag from GCC5 to GCC. Use whichever this checkout defines.
  local toolchain=GCC target=RELEASE
  if grep -q '_GCC5_AARCH64_CC_PATH' "$SRC/edk2/BaseTools/Conf/tools_def.template"; then toolchain=GCC5; fi
  export GCC_AARCH64_PREFIX="${GCC_AARCH64_PREFIX:-aarch64-linux-gnu-}"
  export GCC5_AARCH64_PREFIX="$GCC_AARCH64_PREFIX"
  # No Secure Boot: the iPXE binaries of ipxe-build are unsigned.
  local flags="-D INCLUDE_TFTP_COMMAND=TRUE -D NETWORK_ISCSI_ENABLE=TRUE -D SMC_PCI_SUPPORT=1"
  flags="$flags -D NETWORK_TLS_ENABLE=FALSE -D NETWORK_ALLOW_HTTP_CONNECTIONS=TRUE"
  [ "$UEFI_IPV6" = 1 ] || flags="$flags -D NETWORK_IP6_ENABLE=FALSE"
  case "$UEFI_BUILD_TYPE" in
    debug) target=DEBUG ;;
    warn)
      target=DEBUG
      # 0x80000002 = errors and warnings only; property mask 0x02 = print, but
      # asserts neither break nor dead-loop
      flags="$flags -D DEBUG_PRINT_ERROR_LEVEL=0x80000002 --pcd gEfiMdePkgTokenSpaceGuid.PcdDebugPropertyMask=0x02"
      ;;
  esac
  # options of the platform's component (the last one added, see apply_patches)
  # shellcheck disable=SC2086  # flags are intentionally word-split
  record_flags $flags
  record_option TARGET "$target"
  record_epoch
  [ -z "$HDMI_LINES" ] || record_option "config.txt hdmi_group:hdmi_mode" "$UEFI_HDMI_MODE"
  if [ "$model" = rpi5 ] || [ -n "$PFTF_TFA" ]; then
    # Every Pi firmware image starts with Trusted Firmware-A, which the EDK2
    # build picks up from TFA_BUILD_ARTIFACTS: BL31 on the Pi 4 and Pi 5, BL1
    # and a FIP (BL2 and BL31) on the Pi 3. Same settings as the EDK2 ports'
    # own builds; always a release build. Without it the Pi 3 and Pi 4
    # platforms take prebuilt files of edk2-non-osi (v2.9), with which a CPU
    # that the OS stopped never starts again (fixed upstream by e290b85b6ffd,
    # in the pinned release since v2.16.0).
    # Source patches for Trusted Firmware-A (tfa/patches for every Pi, then
    # patches/<model>-tfa), applied to pristine sources. One that no longer
    # applies fails the build. The Pi 3 and Pi 4 share the tree in /build and
    # build into build/<model>/release, so their results do not collide.
    git -C "$SRC/arm-trusted-firmware" checkout -- .
    # Recorded by their path below tfa/patches and below patches/ (<model>-tfa/...)
    git_component "Trusted Firmware-A" "$model" "$SRC/arm-trusted-firmware" built="$(record_now)"
    local tp
    for tp in /patches/tfa/*.patch "/patches/${model}-tfa"/*.patch; do
      [ -f "$tp" ] || continue
      if ! git -C "$SRC/arm-trusted-firmware" apply --check "$tp" 2>/dev/null; then
        die "patch $(basename "$tp") does not apply to arm-trusted-firmware; upstream changed"
      fi
      git -C "$SRC/arm-trusted-firmware" apply "$tp"
      log "applied $(basename "$tp") (Trusted Firmware-A)"
      case "$tp" in
        /patches/tfa/*) record_patch "${tp#/patches/tfa/}" ;;
        *) record_patch "${tp#/patches/}" ;;
      esac
    done
    log "${model}: building Trusted Firmware-A"
    local tfa_out="$SRC/arm-trusted-firmware/build/${model}/release"
    # the make variables of the build, also recorded as the component's options
    local tfa_opts tfa_opt
    if [ "$model" = rpi3 ]; then
      # The Pi 3 platform is a two-part image: BL1 at the start of the firmware
      # image and a FIP with BL2 and BL31; BL33 (EDK2) is preloaded at 0x30000.
      # The flags are those of the port's prebuilt files (pftf/pitf). The device
      # tree address stays at their 0x10000, not fdt_base as on the Pi 4: given
      # the address of the tree the Pi firmware loads, this BL31 would rewrite
      # that tree's memory reservations, a change in behaviour of its own.
      # "fip" also builds the host tool fiptool (native gcc, OpenSSL headers).
      tfa_opts="RPI3_PRELOADED_DTB_BASE=0x10000 PRELOADED_BL33_BASE=0x30000 SUPPORT_VFP=1 RPI3_USE_UEFI_MAP=1"
      # shellcheck disable=SC2086  # one word per make variable
      make -C "$SRC/arm-trusted-firmware" \
        CROSS_COMPILE="$GCC_AARCH64_PREFIX" \
        PLAT=rpi3 \
        $tfa_opts \
        DEBUG=0 \
        fip all > "/tmp/build-${model}-tfa.log" 2>&1 || { tail -40 "/tmp/build-${model}-tfa.log"; die "${model}: Trusted Firmware-A build failed (log above)"; }
      # RPi3.fdf gives each file a 0x10000 region (BL1 at 0, the FIP at
      # 0x20000); a larger file would overlap the next one
      local tf
      for tf in bl1.bin fip.bin; do
        [ -s "$tfa_out/$tf" ] || die "${model}: Trusted Firmware-A built but $tf is missing"
        [ "$(stat -c %s "$tfa_out/$tf")" -le $((0x10000)) ] || die "${model}: $tf is larger than the 0x10000 bytes the firmware image keeps for it"
      done
    else
      # The device tree address is the one EDK2 uses (fdt_base above); the
      # prebuilt Pi 4 BL31 was built for 0x1F0000, where the tree no longer is.
      # The Pi 4 gets no runtime console (RPI3_RUNTIME_UART=-1, the Pi 3
      # platform's default). PSCI SYSTEM_RESET flushes the runtime console
      # with no time limit before it resets, and that console is the UART on
      # GPIO 14/15 at boot: under UEFI the PL011 (miniuart-bt in config.txt).
      # An OS on the upstream device tree gives the PL011 to the Bluetooth
      # chip with RTS/CTS flow control; when the chip holds CTS with bytes in
      # the FIFO (it stops answering after a kexec), the reset never came.
      tfa_opts="PRELOADED_BL33_BASE=0x20000 RPI3_PRELOADED_DTB_BASE=$(printf '0x%X' "$fdt_base") SUPPORT_VFP=1 SMC_PCI_SUPPORT=1"
      if [ "$model" = rpi4 ]; then tfa_opts="$tfa_opts RPI3_RUNTIME_UART=-1"; fi
      # shellcheck disable=SC2086  # one word per make variable
      make -C "$SRC/arm-trusted-firmware" \
        CROSS_COMPILE="$GCC_AARCH64_PREFIX" \
        PLAT="$model" \
        $tfa_opts \
        DEBUG=0 \
        all > "/tmp/build-${model}-tfa.log" 2>&1 || { tail -40 "/tmp/build-${model}-tfa.log"; die "${model}: Trusted Firmware-A build failed (log above)"; }
      [ -s "$tfa_out/bl31.bin" ] || die "${model}: Trusted Firmware-A built but bl31.bin is missing"
      # the firmware image keeps 0x20000 bytes for it (BL33 starts there)
      [ "$(stat -c %s "$tfa_out/bl31.bin")" -le $((0x20000)) ] || die "${model}: bl31.bin is larger than the 0x20000 bytes the firmware image keeps for it"
    fi
    for tfa_opt in $tfa_opts; do record_option "${tfa_opt%%=*}" "${tfa_opt#*=}"; done
    record_epoch
    flags="$flags -D TFA_BUILD_ARTIFACTS=$tfa_out"
  fi
  log "${model}: building ${dsc_dir}.dsc (${target}, toolchain ${toolchain}, sources ${src_commit})"
  (
    cd "$SRC"
    # edksetup.sh is not written for "set -eu", and it parses the caller's
    # positional parameters as its own options: clear them first.
    set --
    set +eu
    # shellcheck disable=SC1091
    source "$SRC/edk2/edksetup.sh" >/dev/null
    set -eu
    # shellcheck disable=SC2086  # flags are intentionally word-split
    build -a AARCH64 -t "$toolchain" -b "$target" -p "edk2-platforms/Platform/RaspberryPi/${dsc_dir}/${dsc_dir}.dsc" $flags
  ) > "/tmp/build-${model}.log" 2>&1 || { tail -40 "/tmp/build-${model}.log"; die "${model}: EDK2 build failed (log above)"; }
  local fd="$SRC/Build/${dsc_dir}/${target}_${toolchain}/FV/RPI_EFI.fd"
  [ -s "$fd" ] || die "${model}: build finished but $fd is missing or empty"

  # ── Raspberry Pi boot files ────────────────────────────────────────────────
  local f
  for f in $blobs; do fetch "${RPI_FIRMWARE_URL}/raw/${RPI_FIRMWARE_REF}/boot/${f}" "$generic/${f}"; done
  for f in $dtbs;  do fetch "${RPI_FIRMWARE_URL}/raw/${RPI_FIRMWARE_REF}/boot/${f}" "$generic/${f}"; done
  for f in $dtbos; do fetch "${RPI_FIRMWARE_URL}/raw/${RPI_FIRMWARE_REF}/boot/overlays/${f}" "$generic/overlays/${f}"; done
  # UEFI_DT=upstream: the upstream trees (the same rpi-uboot-build serves as
  # rpi/upstream/) in place of Raspberry Pi's, under the names the Pi firmware
  # asks for (upstream_dtbs above). The firmware applies its own fixups and
  # what of config.txt fits them (memory, the MAC address by the ethernet0
  # alias; Pi 5: enable_uart=1 enables the RP1's UART0 node), and EDK2's
  # FdtDxe its own (MAC address, PSCI, the Pi 4's PCIe ranges) before it
  # hands them to the OS.
  if [ "$upstream_dt" = 1 ]; then
    local pair
    rm -rf /tmp/upstream-dt
    bash /dts/build-rpi-upstream.sh /rpi-dts /tmp/upstream-dt dtc "${GCC_AARCH64_PREFIX}gcc" "$model"
    for pair in $upstream_dtbs; do
      case " $dtbs " in *" ${pair%%=*} "*) ;; *) die "${model}: ${pair%%=*} is not one of the trees fetched for this model" ;; esac
      cp "/tmp/upstream-dt/broadcom/${pair#*=}.dtb" "$generic/${pair%%=*}"
    done
    log "${model}: device trees replaced by the upstream ones: ${upstream_dtbs}"
  fi
  printf '%s\n' "$config" > "$generic/config.txt"
  [ -z "$HDMI_LINES" ] || printf '%s\n' "$HDMI_LINES" >> "$generic/config.txt"
  # tryboot.txt: a copy of config.txt. After "reboot '0 tryboot'" (Ubuntu's
  # piboot-try after a kernel update, rpi-eeprom) a Pi 4 or Pi 5 reads
  # tryboot.txt instead of config.txt; over the network a missing file made the
  # Pi 5 ask for it again and again and never boot (2026-11-25).
  cp "$generic/config.txt" "$generic/tryboot.txt"

  cp "$fd" "$generic/RPI_EFI.fd"

  # The rest of the model's components; saved just before the info file.
  # The iPXE driver as the Dockerfile built it: its patches
  # (/ipxe-patches.applied, below patches/ipxe/), its config/local/ defines.
  if [ -n "$ipxe_driver" ]; then
    git_component "iPXE" "$model" /ipxe
    if [ -f /ipxe-patches.applied ]; then
      while read -r p; do record_patch "ipxe/$p"; done < /ipxe-patches.applied
    fi
    record_option "driver" "bin-arm64-efi/${ipxe_target}"
    record_defines /ipxe/src/config/local/*.h
    # the one of the image build, where the driver was compiled
    if [ -s /ipxe.source-date-epoch ]; then record_option SOURCE_DATE_EPOCH "$(cat /ipxe.source-date-epoch)"; fi
  fi
  # The Raspberry Pi files, fetched by commit
  record_component "Raspberry Pi firmware" for="$model" source="$RPI_FIRMWARE_URL" "$(firmware_ref "$RPI_FIRMWARE_REF")"
  if [ "$upstream_dt" = 1 ]; then
    git_component "Linux device trees" "$model" /rpi-dts
  fi
  if [ "$upstream_dt" = 1 ] && [ "$model" = rpi5 ]; then
    record_option rp1-uart0.dtsi "included (dts/)"
    record_option rpi5-wifi-mac.dtsi "included (dts/)"
    record_option rpi5-fan.dtsi "included (dts/)"
    if grep -q 'rp1_pwm1:' /rpi-dts/src/arm64/broadcom/rp1-common.dtsi; then
      record_option rpi5-thermal-pwm.dtsi "not included (upstream has the nodes)"
    else
      record_option rpi5-thermal-pwm.dtsi "included (dts/)"
    fi
  fi
  record_save_components "$record"

  cat > "$info" <<EOF
model=${model}
firmware=uefi
source_commit=${src_commit}
ipxe_driver_commit=$( [ -n "$ipxe_driver" ] && echo "$IPXE_COMMIT" || echo "not used" )
trusted_firmware=$( case "$model" in
  rpi5) echo "$RPI5_TFA patches: ${TFA_PATCHES:-none}" ;;
  *) [ -n "$PFTF_TFA" ] && echo "$PFTF_TFA patches: ${TFA_PATCHES:-none}" || echo "prebuilt by the port (edk2-non-osi)" ;;
esac )
build_type=${UEFI_BUILD_TYPE}
boot_timeout=${UEFI_BOOT_TIMEOUT}
system_table=${table}
device_tree=$( [ "$upstream_dt" = 0 ] && echo firmware || echo "upstream (devicetree-rebasing ${UPSTREAM_DTS}$( [ "$model" != rpi5 ] || echo " + RP1 UART0, Wi-Fi MAC slot, fan" ))" )
hdmi_mode=$( [ -n "$UEFI_HDMI_MODE" ] && echo "$UEFI_HDMI_MODE" || echo auto )
ipv6=${UEFI_IPV6}
start_elf_version=${RPI_FIRMWARE_REF}
dtb_version=${RPI_FIRMWARE_REF}
dtbo_version=${RPI_FIRMWARE_REF}
built=$(date -u +%Y-%m-%dT%H:%M:%SZ)
fingerprint=${fingerprint}
EOF
  log "${model}: done ($(stat -c %s "$generic/RPI_EFI.fd") bytes)"
}

for model in $MODELS; do
  build_model "$model"
done

# ── build record ─────────────────────────────────────────────────────────────
# /out/build-info/rpi-uefi/build.json: the components of every model that is
# built, from this run or an earlier one (see "build record" at the top). The
# stage image publishes it.
record_begin rpi-uefi
for model in rpi3 rpi4 rpi5; do
  [ -f "/out/generic-${model}/RPI_EFI.fd" ] && [ -f "/out/generic-${model}/${model}-uefi.txt" ] || continue
  if [ -f "/out/generic-${model}.record.json" ]; then
    record_join_components "/out/generic-${model}.record.json"
  else
    log "WARNING: generic-${model} has no record (built before build records); its components are missing from build.json. Rebuild it: MODEL=${model}" >&2
  fi
done
record_write_build /out/build-info/rpi-uefi

# ── optional per-device directory ─────────────────────────────────────────────
if [ -n "${SERIAL:-}" ]; then
  rm -rf "/out/tftp/${SERIAL}"
  mkdir -p /out/tftp
  cp -r "/out/generic-${MODELS}" "/out/tftp/${SERIAL}"
  log "per-device directory tftp/${SERIAL}/ populated from generic-${MODELS}"
fi

chown -R "${PUID:-500}:${PGID:-500}" /out
log "done"
ls -lh /out/
