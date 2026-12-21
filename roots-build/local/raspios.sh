#!/bin/sh
# Recipe of the roots-local image (local-run.sh): Raspberry Pi OS Lite
# (64-bit) as a clean root for diskless Raspberry Pis (Pi 3, 4 and 5) that
# mount it over NFS, built from Raspberry Pi's own image on the host that
# runs the image. Sourced by local-run.sh; see README.md, "Local build image".
#
# Version: ROOT_RASPIOS_VERSION, the date of an image directory under
# <ROOTS_LOCAL_RASPIOS_URL>/raspios_lite_arm64-<date>/ (the one the link
# raspios_lite_arm64_latest redirects to is the newest). The image in it is
# checked against Raspberry Pi's signature (keys baked into this image,
# pinned by fingerprint) and the SHA-256 published next to it.
#
# Changes for a root on NFS:
#   - every package upgraded to the newest in Raspberry Pi's and Debian's
#     archives on the day of the build (apt-get full-upgrade); a new kernel's
#     files reach /boot/firmware (kernel8.img and initramfs8 for the Pi 3 and
#     Pi 4, kernel_2712.img and initramfs_2712 for the Pi 5) through the
#     system's own hooks, as on a Pi; the build checks they are the newest
#   - no SD card lines in fstab, no partition resizing
#   - SSH on, no host keys: each machine makes its own at boot (on a shared
#     root a new one at every boot); no key and no password: the boot script
#     hands the key in as the systemd credential ssh.authorized_keys.root
#   - first-boot user dialog and cloud-init off; a login prompt on the display
#   - an empty machine ID (the image's "uninitialized" made every boot a
#     "first boot": systemd then applied its presets, which turned on
#     systemd-networkd next to a NetworkManager that still managed the wired
#     interface, and took the network away under the root), no fixed hostname
#   - swap in compressed RAM only (no 2 GB swap file on NFS)
#   - an initramfs with all drivers (MODULES=most; the default "dep" fails on
#     an NFS root), and scripts/nfs-top/bootif-final-name, which waits for
#     the boot interface's final name before it is looked up by BOOTIF=
#     (initramfs-tools 0.148.4+rpt: the same code and the same race as Debian)
#   - one kernel of each flavour (apt-get autoremove takes the older ones
#     an upgrade leaves, and other packages nothing needs any more), no apt
#     package lists (run apt-get update before the first install)
#   - the packages libnss-myhostname (the machine's own name resolves),
#     overlayroot (overlayroot=tmpfs: a RAM layer over the shared read-only
#     root) and systemd-resolved (name servers from DHCP)
#   - the wired network by systemd-networkd, NetworkManager only for Wi-Fi:
#     networkd keeps the address the kernel set (the boot loader's lease,
#     passed as ip= on the kernel command line) and renews that lease by DHCP
#     with the MAC address as client identity; NetworkManager cannot take
#     over an address it did not set (it leaves the lease to run out, or
#     drops the address and the root with it)
#   - /etc/pxe-root-build: what was built, from which image
# recipe-files: common bootif-final-name

# shellcheck disable=SC2034 # both read by local-run.sh
ROOT_ARCH=arm64
ROOT_VERSION_SETTING=ROOT_RASPIOS_VERSION

# shellcheck source=roots-build/local/common
. "$RECIPES/common"

RASPIOS_URL=${ROOTS_LOCAL_RASPIOS_URL:-https://downloads.raspberrypi.com/raspios_lite_arm64/images}
RASPIOS_URL=${RASPIOS_URL%/}
# Raspberry Pi Downloads Signing Key: the 2025 key (images from 2025-11 on)
# and the 2017 key (images before); built into the image by Dockerfile.local
RASPIOS_KEYRING=$RECIPES/keys/raspberrypi-downloads.gpg

recipe_check() {
  case "$1" in
    [0-9][0-9][0-9][0-9]-[01][0-9]-[0-3][0-9]) ;;
    *) die "ROOT_RASPIOS_VERSION '$1': the date of a Raspberry Pi OS Lite (64-bit) image directory, YYYY-MM-DD (the one raspios_lite_arm64_latest redirects to)" ;;
  esac
}

# Bytes of work files and of the root, for the free-space check, from the
# image of 2026-12-18: 531 MiB compressed and 2976 MiB unpacked (both on disk
# while xz runs), a root of 1963 MiB
recipe_space() {
  echo "$(( (540 + 3000) * 1048576 )) $(( 2000 * 1048576 ))"
}

recipe_settings() {
  record_setting ROOT_RASPIOS_VERSION "${ROOT_RASPIOS_VERSION:-}" "" "$1"
  record_setting ROOTS_LOCAL_RASPIOS_URL "${ROOTS_LOCAL_RASPIOS_URL:-}" "" "images from $RASPIOS_URL"
}

recipe_build() {
  r=$1
  ver=$2

  dir=$RASPIOS_URL/raspios_lite_arm64-$ver
  index=$(fetch_text "$dir/") || die "cannot read $dir/ (ROOT_RASPIOS_VERSION=$ver: no such image directory, or the server cannot be reached)"
  # the image's own name has its build date, which may be a day before the
  # directory's (2025-10-01 in raspios_lite_arm64-2025-10-02)
  img=$(printf '%s\n' "$index" | sed -n 's/.*href="\([0-9-]*-raspios-[a-z]*-arm64-lite\.img\.xz\)".*/\1/p' | sort -u)
  [ "$(printf '%s\n' "$img" | grep -c .)" = 1 ] || die "expected one *-arm64-lite.img.xz in $dir/, found: ${img:-none}"
  log "image: $dir/$img"
  sum=$(fetch_text "$dir/$img.sha256") || die "cannot download $dir/$img.sha256"
  sum=${sum%% *}
  fetch "$dir/$img.sig" "$WORK/$img.sig"
  fetch "$dir/$img" "$WORK/$img"
  log "downloaded $(( $(stat -c %s "$WORK/$img") / 1048576 )) MiB"
  check_sig "$RASPIOS_KEYRING" "$WORK/$img.sig" "$WORK/$img"
  check_sha256 "$WORK/$img" "$sum"
  log "SHA-256 ok"
  xz -d -T"$JOBS" "$WORK/$img"
  image_copy "$WORK/${img%.xz}" "$r"
  rm -f "$WORK/${img%.xz}" "$WORK/$img.sig"
  echo "$dir/$img" > "$r/boot/firmware/SOURCE"

  # No SD card: the root comes from the kernel command line, /boot/firmware is
  # part of it
  sed -i 's/^\(PARTUUID=\)/#\1/' "$r/etc/fstab"
  # SSH on (the image has it off until the boot partition holds a file "ssh").
  # Its host keys are made at boot (host_keys_at_boot below): the image's
  # regenerate_ssh_host_keys.service runs only on systemd's first boot, which
  # a root with an empty machine ID never has.
  mkdir -p "$r/etc/systemd/system/multi-user.target.wants"
  ln -sf /usr/lib/systemd/system/ssh.service "$r/etc/systemd/system/multi-user.target.wants/ssh.service"
  # First-boot user dialog (waits on the console and holds the boot back),
  # partition resizing: off
  ln -sf /dev/null "$r/etc/systemd/system/userconfig.service"
  ln -sf /dev/null "$r/etc/systemd/system/systemd-growfs-root.service"
  # Login prompt on the display: the image leaves it off until that dialog has run
  mkdir -p "$r/etc/systemd/system/getty.target.wants"
  ln -sf /usr/lib/systemd/system/getty@.service "$r/etc/systemd/system/getty.target.wants/getty@tty1.service"
  if [ -d "$r/etc/cloud" ]; then touch "$r/etc/cloud/cloud-init.disabled"; fi
  # Swap: compressed RAM only. The default adds a 2 GB swap file in /var,
  # which is slow on NFS and fails on a read-only root.
  mkdir -p "$r/etc/rpi/swap.conf.d"
  printf '[Main]\nMechanism=zram\n' > "$r/etc/rpi/swap.conf.d/50-nfs-root.conf"
  # initramfs with all drivers: "dep" looks for the root's block device and
  # fails on an NFS root, which breaks every kernel or initramfs update
  sed -i 's/^MODULES=.*/MODULES=most/' "$r/etc/initramfs-tools/initramfs.conf"
  mkdir -p "$r/etc/initramfs-tools/scripts/nfs-top"
  cp "$RECIPES/bootif-final-name" "$r/etc/initramfs-tools/scripts/nfs-top/bootif-final-name"
  chmod 755 "$r/etc/initramfs-tools/scripts/nfs-top/bootif-final-name"

  # Network: the root file system is reached over the wired interface, so
  # systemd-networkd handles it and never drops the address
  mkdir -p "$r/etc/systemd/network"
  cat > "$r/etc/systemd/network/50-nfs-root.network" <<'NET'
# Written by the roots-local image (raspios). The root file system is reached
# over this network: the address the kernel set (the boot loader's lease, from
# the kernel command line) is kept (KeepConfiguration, also at shutdown) and
# its lease renewed by DHCP with the MAC address as client identity, as the
# boot loader asked for it.
[Match]
Name=e*

[Network]
DHCP=ipv4
KeepConfiguration=yes

[DHCPv4]
ClientIdentifier=mac
NET
  # NetworkManager keeps Wi-Fi and leaves the wired interfaces to networkd
  mkdir -p "$r/etc/NetworkManager/conf.d"
  cat > "$r/etc/NetworkManager/conf.d/50-nfs-root.conf" <<'NM'
# Written by the roots-local image (raspios): the wired interfaces are handled
# by systemd-networkd (/etc/systemd/network/50-nfs-root.network), which keeps
# the address the root file system is mounted over. NetworkManager would leave
# it unrenewed or drop it.
[keyfile]
unmanaged-devices=type:ethernet
NM
  # systemd would also turn the ip= argument of the kernel command line into
  # a network setup of its own (systemd-network-generator), for every
  # interface no other file names: a second port or Wi-Fi would get the same
  # fixed address. The file above is the whole setup.
  ln -sf /dev/null "$r/etc/systemd/system/systemd-network-generator.service"
  # The boot waits for one network link to be up, not for every card
  mkdir -p "$r/etc/systemd/system/systemd-networkd-wait-online.service.d"
  cat > "$r/etc/systemd/system/systemd-networkd-wait-online.service.d/any.conf" <<'NET'
[Service]
ExecStart=
ExecStart=/usr/lib/systemd/systemd-networkd-wait-online --any
NET

  # The kernel packages' hook (raspi-firmware's z50-raspi-firmware) copies a
  # new kernel and initramfs to /boot/firmware; it wants that to be a mount
  # point except in a chroot (the build) and on NFS (the running root)
  chroot_up "$r"
  apt_upgrade "$r"
  log "installing overlayroot, libnss-myhostname and systemd-resolved inside the root (rebuilds the initramfs)"
  apt_install "$r" overlayroot libnss-myhostname systemd-resolved
  in_root "$r" systemctl enable systemd-networkd.service systemd-resolved.service > /dev/null 2>&1
  apt_autoremove "$r"
  quiet in_root "$r" apt-get -q clean
  # The kernels iPXE loads are the newest ones of the root
  kernels=
  for flavour in v8:kernel8.img:initramfs8 2712:kernel_2712.img:initramfs_2712; do
    f=${flavour%%:*}
    files=${flavour#*:}
    k=$(in_root "$r" sh -c "ls /boot/vmlinuz-*-rpi-$f 2>/dev/null" | sed 's|^/boot/vmlinuz-||' | sort -V | tail -n 1)
    [ -n "$k" ] || die "no kernel of the flavour rpi-$f in /boot"
    cmp -s "$r/boot/vmlinuz-$k" "$r/boot/firmware/${files%%:*}" || die "/boot/firmware/${files%%:*} is not the newest rpi-$f kernel ($k)"
    cmp -s "$r/boot/initrd.img-$k" "$r/boot/firmware/${files#*:}" || die "/boot/firmware/${files#*:} is not the initramfs of the newest rpi-$f kernel ($k)"
    kernels="$kernels${kernels:+ }$k"
  done
  chroot_down "$r"
  one_kernel "$r" -rpi-v8 -rpi-2712
  boot_files_readable "$r" boot/firmware/kernel8.img boot/firmware/initramfs8 \
    boot/firmware/kernel_2712.img boot/firmware/initramfs_2712
  [ -L "$r/etc/systemd/system/multi-user.target.wants/systemd-networkd.service" ] \
    || die "systemd-networkd is not enabled in the root"

  host_keys_at_boot "$r"
  finish_root "$r"
  write_record "$r" "NAME=raspios" "DISTRIBUTION=Raspberry Pi OS Lite (64-bit)" "UPSTREAM_VERSION=$ver" \
    "ARCH=arm64" "SOURCE=$dir/$img" "SOURCE_SHA256=$sum" "KERNEL_VERSION=$kernels"
  log "kernels: $kernels"
}
