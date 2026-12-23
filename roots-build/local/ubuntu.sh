#!/bin/sh
# Recipe of the roots-local image (local-run.sh): Ubuntu Server for PCs
# (x86-64) as a clean root for diskless machines that mount it over NFS
# (BIOS and UEFI), installed with debootstrap from Ubuntu's archive on the
# host that runs the image. Sourced by local-run.sh; see README.md, "Local
# build image".
#
# Version: ROOT_UBUNTU_AMD64_VERSION, <release>-<YYYYMMDD>, e.g.
# 26.04-20261220. Supported releases: 26.04 only (UBUNTU_SUITES below); any
# other is refused before anything is downloaded.
# The release chooses the suite; the date pins the archive:
# every package comes from Ubuntu's snapshot service, which serves the
# archive as it was at a given time (<ROOTS_LOCAL_UBUNTU_SNAPSHOT>/
# <YYYYMMDD>T000000Z: the start of that day, UTC), checked against Ubuntu's
# archive key from Debian's ubuntu-keyring. The same version built on another
# day or another host gets the same packages; a new date is how a rebuild
# with newer updates is asked for. A date after today is refused: the service
# answers it with the archive of now, which the next build would not get.
#
# In the root:
#   - Ubuntu's generic kernel and an initrd (dracut, with dracut-network)
#     that mounts an NFS root on any machine
#   - every package at the newest version <suite>, <suite>-updates and
#     <suite>-security had at that time (apt-get full-upgrade, phased updates
#     included); one kernel
#   - sources.list names the live archive (ROOTS_LOCAL_UBUNTU_MIRROR), not
#     the snapshot: a machine with a root of its own gets updates with
#     apt-get update and upgrade
#   - boot/netboot/vmlinuz and boot/netboot/initrd.img: the newest kernel and
#     initrd under fixed names, kept current by a hook at every kernel or
#     initrd update; the boot script loads them from there over NFS
#   - SSH on, no host keys (openssh-server's package script makes them; they
#     are removed): each machine makes its own at boot (on a shared root a
#     new one at every boot); no key and no password: the boot script hands
#     the key in as the systemd credential ssh.authorized_keys.root
#   - netplan: DHCP on the wired interfaces with the MAC address as client
#     identity and the address never dropped (critical), so the lease the
#     boot loader got and passed on as a static ip= is the one renewed
#   - the package overlayroot, for the read-only shared mode
#     ("overlayroot=tmpfs" on the kernel command line)
#   - an empty machine ID, no D-Bus machine ID, no fixed hostname
#   - no package lists (run apt-get update before the first install)
#   - /etc/pxe-root-build: what was built
# recipe-files: common

# shellcheck disable=SC2034 # both read by local-run.sh
ROOT_ARCH=amd64
ROOT_VERSION_SETTING=ROOT_UBUNTU_AMD64_VERSION

# shellcheck source=roots-build/local/common
. "$RECIPES/common"

# the archive the built root's sources.list names
UBUNTU_MIRROR=${ROOTS_LOCAL_UBUNTU_MIRROR:-http://archive.ubuntu.com/ubuntu}
UBUNTU_MIRROR=${UBUNTU_MIRROR%/}
# the archive the build installs from: <this>/<YYYYMMDD>T000000Z
UBUNTU_SNAPSHOT=${ROOTS_LOCAL_UBUNTU_SNAPSHOT:-https://snapshot.ubuntu.com/ubuntu}
UBUNTU_SNAPSHOT=${UBUNTU_SNAPSHOT%/}

# The releases this recipe builds, separated by spaces, each as
# <release>=<the archive's name for it>. Add one only after a build and a boot
# of it. Why others are missing: up to 25.10 overlayroot depends on
# initramfs-tools, which conflicts with dracut; 26.10's Release file is
# refused by this image's debootstrap (1.0.141).
UBUNTU_SUITES="26.04=resolute"

# suite_of RELEASE: the archive's name for a release this recipe builds
suite_of() {
  for _s in $UBUNTU_SUITES; do
    if [ "${_s%%=*}" = "$1" ]; then echo "${_s#*=}"; return 0; fi
  done
  return 1
}

recipe_check() {
  suite_of "${1%%-*}" > /dev/null \
    || die "ROOT_UBUNTU_AMD64_VERSION '$1': Ubuntu release '${1%%-*}' is not supported; this recipe builds: $(echo "$UBUNTU_SUITES" | sed 's/=[^ ]*//g') (as <release>-<YYYYMMDD>)"
  case "$1" in
    [0-9][0-9].[01][0-9]-20[0-9][0-9][01][0-9][0-3][0-9]) ;;
    *) die "ROOT_UBUNTU_AMD64_VERSION '$1': <release>-<YYYYMMDD>, e.g. 26.04-$(date -u +%Y%m%d)" ;;
  esac
  _d=${1#*-}
  date -u -d "$_d" +%s > /dev/null 2>&1 || die "ROOT_UBUNTU_AMD64_VERSION '$1': $_d is not a date"
  [ "$_d" -le "$(date -u +%Y%m%d)" ] || die "ROOT_UBUNTU_AMD64_VERSION '$1': $_d is after today ($(date -u +%Y%m%d), UTC). The snapshot service answers a date to come with the archive of now, so the version would not name a fixed set of packages"
}

# Bytes of work files and of the root, for the free-space check, from 26.04
# on 2026-12-20: a root of 1477 MiB, and up to 1300 MiB more while the
# downloaded packages are in the root's apt cache (no work files outside it)
recipe_space() {
  echo "$(( 1300 * 1048576 )) $(( 1600 * 1048576 ))"
}

recipe_settings() {
  record_setting ROOT_UBUNTU_AMD64_VERSION "${ROOT_UBUNTU_AMD64_VERSION:-}" "" "$1"
  record_setting ROOTS_LOCAL_UBUNTU_SNAPSHOT "${ROOTS_LOCAL_UBUNTU_SNAPSHOT:-}" "" "the build installs from $UBUNTU_SNAPSHOT/<date>T000000Z"
  record_setting ROOTS_LOCAL_UBUNTU_MIRROR "${ROOTS_LOCAL_UBUNTU_MIRROR:-}" "" "the built root's sources.list names $UBUNTU_MIRROR"
}

recipe_build() {
  r=$1
  ver=$2

  rel=${ver%-*}
  suite=$(suite_of "$rel")
  stamp=${ver#*-}T000000Z
  snap=$UBUNTU_SNAPSHOT/$stamp

  log "installing Ubuntu $rel ($suite, amd64) with debootstrap from $snap"
  # Debian's debootstrap may not know the newest Ubuntu suites by name; all
  # Ubuntu suites use its script "gutsy". The archive's Release file is
  # checked against Ubuntu's archive keys (Debian's ubuntu-keyring).
  quiet debootstrap --arch=amd64 --components=main,universe \
    --keyring=/usr/share/keyrings/ubuntu-archive-keyring.gpg \
    --include=systemd-sysv,dbus,openssh-server,netplan.io,systemd-resolved,libnss-myhostname,ca-certificates,zstd,less,nano \
    "$suite" "$r" "$snap" /usr/share/debootstrap/scripts/gutsy
  # shellcheck disable=SC1091 # the root's own file
  got=$(. "$r/etc/os-release" && echo "$VERSION_ID")
  [ "$got" = "$rel" ] || die "the suite $suite installed Ubuntu $got, not $rel"

  # For the build: the snapshot. Replaced by the live archive at the end.
  cat > "$r/etc/apt/sources.list" <<SOURCES
deb $snap $suite main universe
deb $snap $suite-updates main universe
deb $snap $suite-security main universe
SOURCES

  # dracut: every initrd it builds can mount an NFS root on any machine
  mkdir -p "$r/etc/dracut.conf.d"
  cat > "$r/etc/dracut.conf.d/50-nfs-root.conf" <<'DRACUT'
# Written by the roots-local image (ubuntu): the root file system is on NFS.
hostonly="no"
add_dracutmodules+=" nfs network "
DRACUT

  # The newest kernel and initrd under fixed names, for the boot script. Run
  # by the kernel packages and by initrd updates.
  mkdir -p "$r/boot/netboot" "$r/etc/kernel/postinst.d" "$r/etc/kernel/postrm.d" "$r/etc/initramfs/post-update.d"
  cat > "$r/etc/kernel/postinst.d/zz-netboot" <<'HOOK'
#!/bin/sh
# Written by the roots-local image (ubuntu): boot/netboot/ holds the newest
# kernel and its initrd under fixed names; the boot script loads them from
# there over NFS.
set -e
k=$(ls /boot/vmlinuz-* 2>/dev/null | sed 's|^/boot/vmlinuz-||' | sort -V | tail -n 1)
[ -n "$k" ] && [ -f "/boot/initrd.img-$k" ] || exit 0
mkdir -p /boot/netboot
cp "/boot/vmlinuz-$k" /boot/netboot/vmlinuz.new
cp "/boot/initrd.img-$k" /boot/netboot/initrd.img.new
chmod 644 /boot/netboot/vmlinuz.new /boot/netboot/initrd.img.new
mv /boot/netboot/vmlinuz.new /boot/netboot/vmlinuz
mv /boot/netboot/initrd.img.new /boot/netboot/initrd.img
echo "$k" > /boot/netboot/version
HOOK
  chmod 755 "$r/etc/kernel/postinst.d/zz-netboot"
  cp "$r/etc/kernel/postinst.d/zz-netboot" "$r/etc/kernel/postrm.d/zz-netboot"
  cp "$r/etc/kernel/postinst.d/zz-netboot" "$r/etc/initramfs/post-update.d/zz-netboot"

  chroot_up "$r"
  apt_upgrade "$r"
  # The pin is real only when the service served the archive of that time:
  # no Release file may be newer than the snapshot (a service that does not
  # know the date would hand out today's)
  limit=$(date -u -d "${ver#*-}" +%s)
  newest=0
  for rel_file in "$r"/var/lib/apt/lists/*_dists_"$suite"*_InRelease; do
    [ -f "$rel_file" ] || die "no Release file of $suite in the root's package lists"
    d=$(sed -n 's/^Date: *//p' "$rel_file" | head -n 1)
    t=$(date -u -d "$d" +%s 2>/dev/null) || die "${rel_file##*/}: cannot read its date '$d'"
    [ "$t" -le "$limit" ] || die "${rel_file##*/} is of $d, after the snapshot time $stamp: $UBUNTU_SNAPSHOT did not serve the archive of that time"
    [ "$t" -le "$newest" ] || newest=$t
  done
  archive_date=$(date -u -d "@$newest" +%Y-%m-%dT%H:%M:%SZ)
  log "archive as of $stamp; its newest Release file is of $archive_date"
  # dracut-network holds dracut's nfs and network modules (only suggested by
  # dracut, so not installed without it); without it dracut stops with
  # "Module 'nfs' cannot be found" and the kernel package fails to install.
  log "installing dracut, nfs-common, overlayroot and the generic kernel inside the root"
  apt_install "$r" dracut dracut-network nfs-common overlayroot
  apt_install "$r" linux-image-generic
  apt_autoremove "$r"
  for m in "$r"/lib/modules/*; do
    k=${m##*/}
    [ -f "$r/boot/vmlinuz-$k" ] || continue
    [ -f "$r/boot/initrd.img-$k" ] || quiet in_root "$r" dracut -q --force "/boot/initrd.img-$k" "$k"
  done
  in_root "$r" /etc/kernel/postinst.d/zz-netboot
  # the newest after the full-upgrade: nothing left to upgrade with the
  # kernel installed
  # shellcheck disable=SC2086 # APT_OPTS holds several words
  left=$(in_root "$r" apt-get $APT_OPTS -s full-upgrade | grep -c '^Inst ' || true)
  [ "$left" = 0 ] || die "$left packages could still be upgraded"
  quiet in_root "$r" apt-get -q clean
  chroot_down "$r"
  [ -f "$r/boot/netboot/vmlinuz" ] && [ -f "$r/boot/netboot/initrd.img" ] || die "no kernel or initrd in boot/netboot"
  k=$(cat "$r/boot/netboot/version")
  one_kernel "$r"
  cmp -s "$r/boot/vmlinuz-$k" "$r/boot/netboot/vmlinuz" || die "boot/netboot/vmlinuz is not the newest kernel ($k)"
  cmp -s "$r/boot/initrd.img-$k" "$r/boot/netboot/initrd.img" || die "boot/netboot/initrd.img is not the initrd of the newest kernel ($k)"
  boot_files_readable "$r" boot/netboot/vmlinuz boot/netboot/initrd.img

  # No disk: the root comes from the kernel command line
  echo "# The root file system is on NFS and comes from the kernel command line." > "$r/etc/fstab"
  # Network: DHCP on the wired interfaces, and never drop the address while
  # the system runs (the root file system depends on it). The MAC address as
  # client identity is what the boot loader uses, whose lease the initrd got
  # as a static ip=; the default (made from the machine ID) would take a
  # second address from the DHCP server, and on a shared root a new one at
  # every boot.
  mkdir -p "$r/etc/netplan"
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
  # The running system's updates come from the live archive: the snapshot
  # never changes, so a machine with a root of its own would get none
  cat > "$r/etc/apt/sources.list" <<SOURCES
deb $UBUNTU_MIRROR $suite main universe
deb $UBUNTU_MIRROR $suite-updates main universe
deb $UBUNTU_MIRROR $suite-security main universe
SOURCES

  host_keys_at_boot "$r"
  finish_root "$r"
  write_record "$r" "NAME=ubuntu" "DISTRIBUTION=Ubuntu Server" "UPSTREAM_VERSION=$ver" "SUITE=$suite" \
    "ARCH=amd64" "SOURCE=$snap" "ARCHIVE_DATE=$archive_date" "KERNEL_VERSION=$k"
  log "kernel: $k"
}
