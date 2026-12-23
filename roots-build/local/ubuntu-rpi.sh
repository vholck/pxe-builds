#!/bin/sh
# Recipe of the roots-local image (local-run.sh): Ubuntu Server for Raspberry
# Pi (64-bit) as a clean root for diskless Raspberry Pis (Pi 3, 4 and 5) that
# mount it over NFS, built from Ubuntu's own preinstalled image on the host
# that runs the image. Sourced by local-run.sh; see README.md, "Local build
# image".
#
# Version: ROOT_UBUNTU_RPI_VERSION, a point release such as 26.04.1 (the file
# ubuntu-<version>-preinstalled-server-arm64+raspi.img.xz). Supported
# releases: 26.04 with its point releases, and 26.10, which builds but which
# no machine has booted yet; any other is refused before anything is
# downloaded (UBUNTU_RELEASES below). The image is looked for
# in <ROOTS_LOCAL_UBUNTU_CDIMAGE>/<release>/release/ and, once Ubuntu has
# moved it there, in <ROOTS_LOCAL_UBUNTU_OLD_RELEASES>/<release>/. The
# checksum list is checked against Ubuntu's CD image signing key (baked into
# this image from Debian's ubuntu-keyring, pinned by fingerprint), the image
# against the list.
#
# Changes for a root on NFS:
#   - every package upgraded to the newest in Ubuntu's archive on the day of
#     the build (apt-get full-upgrade, phased updates included); a new
#     kernel's files reach /boot/firmware/current/, where the boot script
#     loads vmlinuz and initrd.img; the build checks they are the newest
#   - no SD card lines in fstab
#   - no SSH host keys: each machine makes its own at boot (on a shared root
#     a new one at every boot); no key and no password: the boot script hands
#     the key in as the systemd credential ssh.authorized_keys.root
#   - cloud-init off (it would wait for a data source and make the user
#     "ubuntu" with a password that must be changed on the console)
#   - netplan: DHCP on the wired interfaces with the MAC address as client
#     identity and the address never dropped (critical), so the lease the
#     boot loader got and passed on as a static ip= is the one renewed
#   - an initrd that can mount NFS: the package nfs-common, and dracut set to
#     put its NFS and network modules into every initrd it builds
#   - kernel updates reach the boot files the boot script loads: flash-kernel
#     runs although the kernel was started through EFI, Ubuntu's
#     try-and-swap (piboot-try, which needs the Pi firmware's tryboot and a
#     rename NFS cannot do) is off, and the service netboot-boot-assets moves
#     a new set from /boot/firmware/new/ to current/ (the previous one to
#     old/) at shutdown and at boot, readable by everyone (flash-kernel
#     copies kernel and initrd as 0600, which the boot loader cannot read
#     over NFS)
#   - one kernel (apt-get autoremove takes the older ones the upgrade leaves,
#     and other packages nothing needs any more), no apt package lists (run
#     apt-get update before the first install)
#   - an empty machine ID and no fixed hostname
#   - /etc/pxe-root-build: what was built, from which image
# recipe-files: common

# shellcheck disable=SC2034 # both read by local-run.sh
ROOT_ARCH=arm64
ROOT_VERSION_SETTING=ROOT_UBUNTU_RPI_VERSION

# shellcheck source=roots-build/local/common
. "$RECIPES/common"

UBUNTU_CDIMAGE=${ROOTS_LOCAL_UBUNTU_CDIMAGE:-https://cdimage.ubuntu.com/releases}
UBUNTU_CDIMAGE=${UBUNTU_CDIMAGE%/}
UBUNTU_OLD=${ROOTS_LOCAL_UBUNTU_OLD_RELEASES:-https://old-releases.ubuntu.com/releases}
UBUNTU_OLD=${UBUNTU_OLD%/}
# Ubuntu CD Image Automatic Signing Key (2012); built into the image by
# Dockerfile.local
UBUNTU_KEYRING=$RECIPES/keys/ubuntu-cdimage.gpg

# The releases this recipe builds, separated by spaces, each with its point
# releases. Add one only after a build of it, and say at the top and in
# README.md whether a machine has booted it. Images up to 25.10 have no
# dracut, which builds the initrd.
UBUNTU_RELEASES="26.04 26.10"

recipe_check() {
  for _s in $UBUNTU_RELEASES; do
    case "$1" in "$_s"|"$_s".[1-9]|"$_s".[1-9][0-9]) return 0 ;; esac
  done
  die "ROOT_UBUNTU_RPI_VERSION '$1' is not supported; this recipe builds these Ubuntu releases and their point releases (e.g. 26.04.1): $UBUNTU_RELEASES"
}

# Bytes of work files (compressed and unpacked image) and of the root, for
# the free-space check. Measured with 26.04.1: the whole build took 5.0 to
# 6.1 GiB at its peak (README, "Measured"), while the image, 1457 MiB
# compressed and sparse when unpacked, and the copy of its root are on disk
# together; after that the root alone, 3682 MiB at most while packages are
# installed and 2721 MiB when done. The two figures add up to a little more
# than that peak (the check adds 10 %)
recipe_space() {
  echo "$(( 3000 * 1048576 )) $(( 3700 * 1048576 ))"
}

recipe_settings() {
  record_setting ROOT_UBUNTU_RPI_VERSION "${ROOT_UBUNTU_RPI_VERSION:-}" "" "$1"
  record_setting ROOTS_LOCAL_UBUNTU_CDIMAGE "${ROOTS_LOCAL_UBUNTU_CDIMAGE:-}" "" "images from $UBUNTU_CDIMAGE"
  record_setting ROOTS_LOCAL_UBUNTU_OLD_RELEASES "${ROOTS_LOCAL_UBUNTU_OLD_RELEASES:-}" "" "retired point releases from $UBUNTU_OLD"
}

# netboot_assets ROOT: what netboot-boot-assets does at boot, done now
netboot_assets() {
  in_root "$1" /usr/local/sbin/netboot-boot-assets
}

recipe_build() {
  r=$1
  ver=$2

  rel=$(echo "$ver" | cut -d. -f1-2)
  img=ubuntu-$ver-preinstalled-server-arm64+raspi.img.xz
  base=
  for b in "$UBUNTU_CDIMAGE/$rel/release" "$UBUNTU_OLD/$rel"; do
    rm -f "$WORK/SHA256SUMS" "$WORK/SHA256SUMS.gpg"
    # shellcheck disable=SC2086 # CURL holds several words
    $CURL -o "$WORK/SHA256SUMS" "$b/SHA256SUMS" 2>/dev/null || continue
    fetch "$b/SHA256SUMS.gpg" "$WORK/SHA256SUMS.gpg"
    check_sig "$UBUNTU_KEYRING" "$WORK/SHA256SUMS.gpg" "$WORK/SHA256SUMS"
    if awk -v f="*$img" '$2 == f {found = 1} END {exit !found}' "$WORK/SHA256SUMS"; then base=$b; break; fi
    log "$img is not in $b/SHA256SUMS"
  done
  [ -n "$base" ] || die "ROOT_UBUNTU_RPI_VERSION=$ver: $img is in neither $UBUNTU_CDIMAGE/$rel/release/ nor $UBUNTU_OLD/$rel/ (or neither can be reached)"
  sum=$(awk -v f="*$img" '$2 == f {print $1}' "$WORK/SHA256SUMS")
  [ -n "$sum" ] || die "no checksum for $img in $base/SHA256SUMS"
  log "image: $base/$img"
  fetch "$base/$img" "$WORK/$img"
  log "downloaded $(( $(stat -c %s "$WORK/$img") / 1048576 )) MiB"
  check_sha256 "$WORK/$img" "$sum"
  log "signature of the checksum list and SHA-256 ok"
  rm -f "$WORK/SHA256SUMS" "$WORK/SHA256SUMS.gpg"
  xz -d -T"$JOBS" "$WORK/$img"
  image_copy "$WORK/${img%.xz}" "$r"
  rm -f "$WORK/${img%.xz}"
  echo "$base/$img" > "$r/boot/firmware/SOURCE"

  # No SD card: the root comes from the kernel command line
  sed -i 's/^\(LABEL=\)/#\1/' "$r/etc/fstab"
  touch "$r/etc/cloud/cloud-init.disabled"
  # Network: DHCP on the wired interface, and never drop the address while
  # the system runs (the root file system depends on it). The MAC address as
  # client identity is what the boot loader uses, whose lease the initrd got
  # as a static ip=; the default (made from the machine ID) would take a
  # second address from the DHCP server, and on a shared root a new one at
  # every boot.
  cat > "$r/etc/netplan/50-nfs-root.yaml" <<'NETPLAN'
network:
  version: 2
  ethernets:
    nfsroot:
      match:
        name: "e*"
      dhcp4: true
      dhcp-identifier: mac
      critical: true
NETPLAN
  chmod 600 "$r/etc/netplan/50-nfs-root.yaml"
  # Kernel updates. Ubuntu 26.04 writes new boot files to boot/firmware/new/
  # (flash-kernel, method pi-try) and lets the Pi's firmware try them once
  # (piboot-try: a "tryboot" reboot, then new/ and current/ swapped). Over the
  # network none of that works: flash-kernel does nothing when the kernel was
  # started through EFI (U-Boot and iPXE start it that way), the boot script
  # always loads current/, and the swap needs a rename NFS cannot do (mv
  # --exchange). So flash-kernel runs despite EFI, the try-and-swap services
  # are off, and netboot-boot-assets moves new/ to current/ (the previous set
  # to old/) at shutdown and at boot: the next boot starts the new kernel.
  # There is no automatic fallback to the old set; old/ keeps it for a manual
  # move back.
  mkdir -p "$r/etc/flash-kernel" "$r/usr/local/sbin" "$r/etc/systemd/system/multi-user.target.wants"
  echo yes > "$r/etc/flash-kernel/ignore-efi"
  ln -sf /dev/null "$r/etc/systemd/system/piboot-try-reboot.service"
  ln -sf /dev/null "$r/etc/systemd/system/piboot-try-validate.service"
  cat > "$r/usr/local/sbin/netboot-boot-assets" <<'ASSETS'
#!/bin/sh
# Written by the roots-local image (ubuntu-rpi; root on NFS): makes the boot
# files flash-kernel wrote to /boot/firmware/new/ the ones the boot script
# loads (/boot/firmware/current/); the previous set goes to /boot/firmware/old/.
set -eu
fw=/boot/firmware
[ -f "$fw/new/state" ] || exit 0
rm -rf "$fw/old"
mv "$fw/current" "$fw/old"
mv "$fw/new" "$fw/current"
# flash-kernel copies kernel and initrd with the mode they have in /boot
# (0600); the boot loader reads them over NFS without root's rights
chmod -R u=rwX,go=rX "$fw/current"
echo good > "$fw/current/state"
echo "netboot-boot-assets: the new boot files are now in $fw/current (previous set in $fw/old)"
ASSETS
  chmod 755 "$r/usr/local/sbin/netboot-boot-assets"
  cat > "$r/etc/systemd/system/netboot-boot-assets.service" <<'UNIT'
[Unit]
Description=Use the Raspberry Pi boot files of a kernel update at the next boot (root on NFS)
RequiresMountsFor=/boot/firmware
[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/netboot-boot-assets
ExecStop=/usr/local/sbin/netboot-boot-assets
[Install]
WantedBy=multi-user.target
UNIT
  ln -sf ../netboot-boot-assets.service "$r/etc/systemd/system/multi-user.target.wants/netboot-boot-assets.service"

  chroot_up "$r"
  mount --bind "$r/boot/firmware" "$r/boot/firmware"
  # flash-kernel finds no Raspberry Pi in a build container, and does nothing
  # in a container or chroot unless forced (in_root adds FK_FORCE=yes): name
  # one. All Pi models are in one entry of its database (patterns such as
  # "Raspberry Pi 4 Model B *"), which installs the same files for each:
  # kernel, initrd, all Pi device trees and overlays, method pi-try.
  FK_MACHINE="Raspberry Pi 4 Model B Rev 1.5"
  apt_upgrade "$r"
  log "installing nfs-common and building the initrd with NFS inside the root"
  apt_install "$r" nfs-common
  # before the initrds are built again: none for a kernel that goes
  apt_autoremove "$r"
  # dracut: every initrd it builds can mount an NFS root on any machine.
  # Written only now: with it in place, the initrds the upgrade builds fail
  # while nfs-common is missing ("Module 'nfs' cannot be installed").
  mkdir -p "$r/etc/dracut.conf.d"
  cat > "$r/etc/dracut.conf.d/50-nfs-root.conf" <<'DRACUT'
# Written by the roots-local image (ubuntu-rpi): the root file system is on NFS.
hostonly="no"
add_dracutmodules+=" nfs network "
DRACUT
  k=$(cd "$r/boot" && ls vmlinuz-* | sed 's/^vmlinuz-//' | sort -V | tail -n 1)
  [ -n "$k" ] || die "no kernel in /boot"
  for m in "$r"/lib/modules/*; do
    kv=${m##*/}
    [ -f "$r/boot/vmlinuz-$kv" ] || continue
    quiet in_root "$r" dracut -q --force "/boot/initrd.img-$kv" "$kv"
  done
  # The newest kernel with that initrd into new/ (flash-kernel), then into
  # current/, as netboot-boot-assets does at the next boot
  quiet in_root "$r" flash-kernel "$k"
  netboot_assets "$r" > /dev/null
  rm -rf "$r/boot/firmware/old"
  FK_MACHINE=
  quiet in_root "$r" apt-get -q clean
  chroot_down "$r"
  one_kernel "$r"
  cmp -s "$r/boot/vmlinuz-$k" "$r/boot/firmware/current/vmlinuz" || die "/boot/firmware/current/vmlinuz is not the newest kernel ($k)"
  cmp -s "$r/boot/initrd.img-$k" "$r/boot/firmware/current/initrd.img" || die "/boot/firmware/current/initrd.img is not the initrd of the newest kernel ($k)"
  boot_files_readable "$r" boot/firmware/current/vmlinuz boot/firmware/current/initrd.img

  host_keys_at_boot "$r"
  finish_root "$r"
  write_record "$r" "NAME=ubuntu-rpi" "DISTRIBUTION=Ubuntu Server for Raspberry Pi" "UPSTREAM_VERSION=$ver" \
    "ARCH=arm64" "SOURCE=$base/$img" "SOURCE_SHA256=$sum" "KERNEL_VERSION=$k"
  log "kernel: $k"
}
