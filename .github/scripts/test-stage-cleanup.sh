#!/bin/sh
# Tests of the cleanup in the stage scripts that publish into a TFTP root
# (README.md: "A stage image deletes only the files listed in its own
# manifest"). Each script is run on a temporary directory, its fixed paths
# (/assets, /out, /config) rewritten to it:
#   1. a first start (no manifest) leaves every file it does not ship alone,
#      also files with the names an image ships or used to ship;
#   2. a later start removes a file the previous manifest listed and the image
#      no longer ships, and nothing else.
# Run from anywhere: sh .github/scripts/test-stage-cleanup.sh

set -u
here=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failed=0
fail() { echo "FAIL: $*" >&2; failed=$((failed + 1)); }

# run_stage SCRIPT DIR: runs SCRIPT with /assets, /out, /config and /tmp under
# DIR, so a run leaves nothing on the machine and two runs do not share a file.
# Owner: the current user (chown to oneself needs no root).
run_stage() {
    # /tmp first and through a placeholder: DIR is itself below /tmp
    sed -e "s|/tmp/|@TMP@/|g" -e "s|/assets/|$2/assets/|g" -e "s|^OUT=/out\$|OUT=$2/out|" \
        -e "s|^CONF=/config\$|CONF=$2/config|" -e "s|@TMP@/|$2/tmp/|g" "$1" > "$2/stage.sh"
    mkdir -p "$2/tmp"
    PUID=$(id -u) PGID=$(id -g) LAN_GATEWAY=192.168.1.1 LAN_NETMASK=255.255.255.0 \
        PXE_LAN_IP=192.168.1.10 IPXE_CHAIN_URI=http://example.invalid/menu.ipxe \
        sh "$2/stage.sh" > "$2/log" 2>&1 || { cat "$2/log" >&2; fail "$1 failed"; }
}

# check SCRIPT IMAGE SHIPPED FOREIGN...: SHIPPED is a file the image ships
# (path below the TFTP root), FOREIGN are files already in the TFTP root.
check() {
    script=$1 image=$2 shipped=$3
    shift 3
    d="$tmp/$image"
    mkdir -p "$d/assets/tftp/build-info/$image" "$d/out" "$d/config"
    mkdir -p "$d/assets/tftp/$(dirname "$shipped")"
    echo new > "$d/assets/tftp/$shipped"
    # what the iPXE stage reads besides the tree
    echo "iPXE test" > "$d/assets/tftp/build-info/$image/version.extra"
    echo iPXE-test > "$d/assets/tftp/build-info/$image/product-name"
    printf '%s\n' 'dhcp-range=@PXE_LAN_IP@,proxy,@LAN_NETMASK@' '#@BIOS_UNDI_MACS@' > "$d/assets/dnsmasq.conf"
    # the rpi-uboot stage publishes these two last, by name
    if [ "$image" = rpi-uboot ]; then
        echo "[all]" > "$d/assets/tftp/config.txt"
        echo "[all]" > "$d/assets/tftp/tryboot.txt"
    fi
    for f in "$@"; do
        mkdir -p "$d/out/$(dirname "$f")"
        echo foreign > "$d/out/$f"
    done

    # 1. first start
    run_stage "$here/$script" "$d"
    for f in "$@"; do
        [ -f "$d/out/$f" ] || fail "$script: first start deleted $f, which it did not write"
    done
    [ -f "$d/out/build-info/$image/published-files" ] || fail "$script: no manifest written"
    grep -qxF "$shipped" "$d/out/build-info/$image/published-files" 2>/dev/null \
        || fail "$script: manifest does not list $shipped"

    # 2. a later image no longer ships $shipped: removed; the rest stays
    rm "$d/assets/tftp/$shipped"
    echo new > "$d/assets/tftp/$shipped.next"
    run_stage "$here/$script" "$d"
    [ ! -e "$d/out/$shipped" ] || fail "$script: $shipped (no longer shipped) was not removed"
    [ -f "$d/out/$shipped.next" ] || fail "$script: $shipped.next was not published"
    for f in "$@"; do
        [ -f "$d/out/$f" ] || fail "$script: second start deleted $f, which it did not write"
    done
}

# Foreign files: names that are common in a PXE root, and names these images
# shipped in an older layout.
check ipxe-build/stage.sh ipxe ipxe/boot.ipxe \
    undionly.kpxe undionly.kpxe.0 snponly-x86_64.efi ipxe-x86_64.efi ipxe-arm64.efi \
    boot.ipxe netbootxyz.ipxe hosts/README.txt ipxe/hosts/02-00-00-00-00-01.ipxe
check rpi-uboot-build/stage.sh rpi-uboot rpi/u-boot-rpi4.bin \
    u-boot-rpi4.bin rpi4.txt bcm2711-rpi-4-b.dtb overlays/miniuart-bt.dtbo \
    1234abcd/config.txt

if [ "$failed" -eq 0 ]; then
    echo "test-stage-cleanup.sh: all passed"
else
    echo "test-stage-cleanup.sh: $failed failed" >&2
    exit 1
fi
