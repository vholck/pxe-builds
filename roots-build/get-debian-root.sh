#!/bin/sh
# Build Debian as a clean root file system for diskless machines that mount
# their root over NFS (read-only and shared, or copied per machine). Built in
# CI by .github/workflows/build-roots.yml and published as a release asset;
# also runnable by hand on any Linux host with Docker:
#
#   sh get-debian-root.sh <target dir>
#   DEBIAN_ARCH=arm64 DEBIAN_KERNEL=backports sh get-debian-root.sh /srv/nfs/ro/debian-arm64
#
# It installs Debian with debootstrap (packages checked against Debian's
# archive key) into exactly <target dir>, which must not exist yet. The root
# is built in <target dir>.partial and renamed when it is complete.
# Environment:
#   DEBIAN_SUITE        default trixie
#   DEBIAN_ARCH         amd64 (default) or arm64
#   DEBIAN_KERNEL       suite (default) or backports: the kernel from
#                       <suite>-backports instead of the suite's own. A
#                       Raspberry Pi needs it (arm64): Debian 13's kernel 6.12
#                       stops early in its boot on a Pi 3 with current Pi
#                       firmware (serial output turns to garbage, no network),
#                       and has no driver for the Pi 5's Ethernet. With 7.3
#                       from backports a Pi 3 runs.
#   ROOT_PASSWORD_HASH  optional, from "openssl passwd -6": gives root a
#                       password for the login prompt on the display and the
#                       serial console. Without it the console login is off
#                       (root has no password); SSH is key-only either way.
#   SSH_KEY_FILE        optional: a public key file written to
#                       /root/.ssh/authorized_keys. Leave it out for a root
#                       that is shared or published: hand the key in at boot
#                       instead (below).
#   GITHUB_SHA, GITHUB_REPOSITORY, GITHUB_SERVER_URL
#                       optional (set in GitHub Actions): recorded as the
#                       source of the build in /etc/pxe-root-build.
#
# Personal settings at boot: the root carries no key and no password. systemd
# (252 and later; Debian 13 has 257) writes the credential
# ssh.authorized_keys.root to root's authorized_keys when that file is
# missing, so a key is handed in on the kernel command line:
#   systemd.set_credential=ssh.authorized_keys.root:ssh-ed25519 AAAA... me@host
#
# In the root:
#   - Debian's kernel and an initramfs that mounts an NFS root on any machine
#     (all drivers, NFS and overlay modules, and the network drivers of the
#     machines the root is for; see check-root.sh), and a script in it that
#     waits for the boot interface's final name before initramfs-tools looks
#     the interface up by BOOTIF= (a rename by udev after that lookup hung
#     the boot)
#   - boot/netboot/vmlinuz and boot/netboot/initrd.img: copies of the newest
#     kernel and initramfs under fixed names, kept up to date by a hook at
#     every kernel or initramfs update; iPXE loads them from there over NFS
#   - SSH on, without a key unless SSH_KEY_FILE is given, and without host
#     keys: each machine makes its own at boot (Debian's sshd-keygen.service,
#     with a drop-in that lets it run at every boot, not only on systemd's
#     first boot). On a shared root that is a new key at every boot
#   - systemd-networkd and systemd-resolved: networkd keeps the address the
#     initramfs set (iPXE's lease, passed on the kernel command line as ip=)
#     and renews that lease by DHCP (NetworkManager cannot: it leaves the
#     interface alone and the lease runs out, or drops the address when told
#     to manage it, and the root with it)
#   - systemd-timesyncd, on: sets the clock from the NTP servers the DHCP
#     lease names (through networkd), otherwise from Debian's pool. Many of
#     the machines a root is for have no battery-backed clock (a Raspberry
#     Pi 3 or 4, a Pi 5 without the battery) and start hours or years off;
#     apt then refuses the archive ("Not live until ...") and TLS fails
#   - the package overlayroot, for the read-only shared mode: with
#     "overlayroot=tmpfs" on the kernel command line the initramfs lays a RAM
#     layer over the root; without it nothing changes
#   - arm64 only: firmware-brcm80211 (non-free-firmware), the Wi-Fi firmware
#     and nvram files of the Raspberry Pi 3, 4 and 5, so wlan0 exists
#   - an empty machine ID and no fixed hostname (a per-machine copy gets its
#     own; machines on a shared root get their name from the kernel command
#     line)
#   - /etc/pxe-root-build: what was built (suite, architecture, kernel, date,
#     source commit)
# Next to the root, <target dir>.packages lists the installed packages
# ("dpkg-query -W": name and version, one per line).
#
# For an architecture other than the host's, the installation runs under
# emulation (QEMU, registered for the duration of the script by the image
# tonistiigi/binfmt) and takes much longer. CI builds on native runners and
# never needs it.
set -eu

usage="usage: get-debian-root.sh <target dir>"
TARGET=${1:?$usage}
SUITE=${DEBIAN_SUITE:-trixie}
ARCH=${DEBIAN_ARCH:-amd64}
KERNEL=${DEBIAN_KERNEL:-suite}
case "$KERNEL" in suite|backports) ;; *) echo "DEBIAN_KERNEL must be suite or backports" >&2; exit 1 ;; esac
# Container debootstrap runs in: name:tag@digest, for trixie the value of
# IMAGE_DEBIAN_TRIXIE in build.env (lint checks that the two agree). Another
# DEBIAN_SUITE takes that suite's image by its tag, not pinned.
case "$SUITE" in
  trixie) DEBIAN_IMAGE=debian:trixie-slim@sha256:353279db7fe205451ab3aaf24621c31ce51c344b72fc8a1e9e8003dc03833747 ;;
  *) DEBIAN_IMAGE=debian:$SUITE-slim ;;
esac
# Registers and removes QEMU user emulation: name:tag@digest (lint checks
# that every copy of it in the repository agrees)
BINFMT_IMAGE=tonistiigi/binfmt:qemu-v10.2.3-68@sha256:400a4873b838d1b89194d982c45e5fb3cda4593fbfd7e08a02e76b03b21166f0

TARGET=${TARGET%/}
PARENT=$(dirname "$TARGET")
NAME=$(basename "$TARGET")
[ -d "$PARENT" ] || { echo "no directory $PARENT" >&2; exit 1; }
PARENT=$(cd "$PARENT" && pwd)
[ ! -e "$PARENT/$NAME" ] || { echo "$PARENT/$NAME exists; delete it first or give another target" >&2; exit 1; }

KEY=
if [ -n "${SSH_KEY_FILE:-}" ]; then
  [ -f "$SSH_KEY_FILE" ] || { echo "no file $SSH_KEY_FILE" >&2; exit 1; }
  KEY=$(cd "$(dirname "$SSH_KEY_FILE")" && pwd)/$(basename "$SSH_KEY_FILE")
fi

SOURCE=
if [ -n "${GITHUB_SHA:-}" ]; then
  SOURCE="${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY:-}@${GITHUB_SHA}"
fi

case "$ARCH" in
  amd64) machine=x86_64 ;;
  arm64) machine=aarch64 ;;
  *) echo "DEBIAN_ARCH must be amd64 or arm64" >&2; exit 1 ;;
esac
# Programs of another architecture run under QEMU. It is registered here when
# it is missing and taken away again at the end, but only by the last of the
# root and disk scripts that use it: QEMU_USERS holds one file per running
# script, and "registered" when one of them did the registration. A
# registration that was there before is left alone.
emu=0
QEMU_USERS=/tmp/pxe-root-qemu-$machine
qemu_lock() {
  n=0
  until mkdir "$QEMU_USERS.lock" 2>/dev/null; do
    n=$((n + 1))
    if [ "$n" -gt 120 ]; then
      echo "taking over $QEMU_USERS.lock (held for two minutes: left by a script that was killed)" >&2
      break
    fi
    sleep 1
  done
}
qemu_unlock() { rmdir "$QEMU_USERS.lock" 2>/dev/null || true; }
if [ "$(uname -m)" != "$machine" ]; then
  qemu_lock
  mkdir -p "$QEMU_USERS"
  if [ ! -e "/proc/sys/fs/binfmt_misc/qemu-$machine" ]; then
    echo "registering QEMU for $ARCH programs (removed again at the end)"
    docker run --rm --privileged "$BINFMT_IMAGE" --install "$ARCH" >/dev/null
    : > "$QEMU_USERS/registered"
  fi
  : > "$QEMU_USERS/$$"
  emu=1
  qemu_unlock
fi
cleanup() {
  [ "$emu" = 1 ] || return 0
  qemu_lock
  rm -f "$QEMU_USERS/$$"
  others=0
  for f in "$QEMU_USERS"/[0-9]*; do
    [ -e "$f" ] || continue
    # a script that was killed leaves its file behind
    if kill -0 "${f##*/}" 2>/dev/null; then others=1; else rm -f "$f"; fi
  done
  if [ "$others" = 0 ]; then
    if [ -e "$QEMU_USERS/registered" ]; then
      docker run --rm --privileged "$BINFMT_IMAGE" --uninstall "qemu-$machine" >/dev/null 2>&1 || true
    fi
    rm -rf "$QEMU_USERS"
  fi
  qemu_unlock
}
trap cleanup EXIT

# Docker's classic image store (overlay2; not the containerd store) keeps one
# architecture per digest and refuses to pull another one ("cannot overwrite
# digest"). So an image of the other architecture, from an earlier build, is
# removed first. That fails while a container uses it: on such a store, build
# the two architectures one after the other, not at the same time.
case "$DEBIAN_IMAGE" in
  *@*)
    case "$(docker info -f '{{json .DriverStatus}}' 2>/dev/null)" in
      *io.containerd.snapshotter*) ;;
      *)
        have=$(docker image inspect -f '{{.Architecture}}' "$DEBIAN_IMAGE" 2>/dev/null || true)
        if [ -n "$have" ] && [ "$have" != "$ARCH" ]; then
          echo "removing the $have image of $DEBIAN_IMAGE: this image store cannot hold it and the $ARCH one"
          docker image rm "$DEBIAN_IMAGE" >/dev/null ||
            echo "could not remove it: is a build for $have running, or a container of that image left?" >&2
        fi ;;
    esac ;;
esac

keymount=
[ -z "$KEY" ] || keymount="-v $KEY:/key.pub:ro"
# --privileged: debootstrap makes device nodes and the installation runs in a
# chroot with /proc, /sys and /dev.
# shellcheck disable=SC2086 # $keymount is empty or two words
docker run --rm -i --privileged --platform "linux/$ARCH" -v "$PARENT:/data" $keymount \
  -e NAME="$NAME" -e SUITE="$SUITE" -e ARCH="$ARCH" -e KERNEL="$KERNEL" \
  -e ROOT_PASSWORD_HASH="${ROOT_PASSWORD_HASH:-}" -e SOURCE="$SOURCE" \
  "$DEBIAN_IMAGE" sh -eu <<'EOF'
export DEBIAN_FRONTEND=noninteractive
dst=/data/$NAME
[ -e "$dst" ] && { echo "$dst exists; delete it first or give another target" >&2; exit 1; }
r=$dst.partial
rm -rf "$r"
apt-get -q update >/dev/null
apt-get -q -y --no-install-recommends install debootstrap >/dev/null

echo "installing Debian $SUITE ($ARCH) into $dst ..."
debootstrap --arch="$ARCH" \
  --include=systemd-sysv,dbus,openssh-server,systemd-resolved,systemd-timesyncd,libnss-myhostname,ca-certificates,initramfs-tools,busybox,zstd,less,nano \
  "$SUITE" "$r" http://deb.debian.org/debian >/dev/null

trap 'umount "$r/proc" "$r/sys" "$r/dev/pts" "$r/dev" 2>/dev/null || true' EXIT
mount -t proc proc "$r/proc"
mount -t sysfs sys "$r/sys"
mount --bind /dev "$r/dev"
mount -t devpts devpts "$r/dev/pts"

cat > "$r/etc/apt/sources.list" <<SOURCES
deb http://deb.debian.org/debian $SUITE main non-free-firmware
deb http://deb.debian.org/debian $SUITE-updates main non-free-firmware
deb http://security.debian.org/debian-security $SUITE-security main non-free-firmware
SOURCES
# The kernel from backports (DEBIAN_KERNEL=backports): only the kernel is
# taken from there, and "apt upgrade" in the root keeps following it.
if [ "$KERNEL" = backports ]; then
  echo "deb http://deb.debian.org/debian $SUITE-backports main non-free-firmware" > "$r/etc/apt/sources.list.d/backports.list"
fi

# busybox (above): overlayroot's initramfs script needs grep and others, which
# an initramfs without busybox does not have; it then leaves the shared root
# without its RAM layer.
# initramfs for an NFS root on any machine: all drivers (the default "dep"
# looks for the root's block device and fails on NFS), the NFS client and
# the overlay file system for the shared mode
sed -i 's/^MODULES=.*/MODULES=most/' "$r/etc/initramfs-tools/initramfs.conf"
printf 'nfs\nnfsv3\noverlay\n' >> "$r/etc/initramfs-tools/modules"
# The network drivers of the machines this root is for, added to the
# initramfs without loading them by force (udev loads the one a machine has).
# "most" should carry them already; this makes sure, and check-root.sh tests
# for the same list. A name the kernel does not have is skipped.
#   arm64: Pi 3 (smsc95xx, lan78xx), Pi 4 (genet: the bcmgenet driver), Pi 5 (macb behind the
#          RP1 chip: rp1_pci, its clock and pin drivers, the PCIe host, and the
#          MSI controller of that PCIe link, irq_bcm2712_mip: "most" leaves out
#          drivers/irqchip, and without it the PCIe host waits out the 10 s
#          probe timeout, comes up without MSI and rp1_pci fails with "Failed
#          to allocate MSI-X vectors": no Ethernet, no NFS root; kernel 7.3.4
#          on a Pi 5 under UEFI, 2026-12-01)
#   amd64: common PC and VM cards
case "$ARCH" in
  arm64) nics="smsc95xx lan78xx genet macb rp1_pci clk_rp1 pinctrl_rp1 pcie_brcmstb irq_bcm2712_mip" ;;
  *) nics="e1000 e1000e igb r8169 virtio_net virtio_pci" ;;
esac
cat > "$r/etc/initramfs-tools/hooks/netboot-nics" <<HOOK
#!/bin/sh
# Written by get-debian-root.sh: the network drivers of the machines this
# root is for, so the initramfs can reach the NFS root on each of them.
[ "\$1" = prereqs ] && exit 0
. /usr/share/initramfs-tools/hook-functions
for m in $nics; do
  manual_add_modules "\$m" 2>/dev/null || true
done
HOOK
chmod 755 "$r/etc/initramfs-tools/hooks/netboot-nics"

# The boot interface under its final name. With BOOTIF=01-<mac> and no
# interface in ip=, initramfs-tools' configure_networking looks the card up by
# its MAC address and keeps the name the card has at that moment; only then
# does it wait for udev. When udev renames the card after the lookup (eth0 to
# end0 on a Raspberry Pi, to enp1s0 or similar on a PC), every later try asks
# for the old name and the boot hangs without its root ("ipconfig: eth0:
# SIOCGIFINDEX: No such device"; initramfs-tools 0.148.4 in trixie to 0.151
# in sid). This script runs before that lookup (nfs-top comes before
# configure_networking) and waits until the card is there and udev has
# finished with it.
mkdir -p "$r/etc/initramfs-tools/scripts/nfs-top"
cat > "$r/etc/initramfs-tools/scripts/nfs-top/bootif-final-name" <<'HOOK'
#!/bin/sh
# Written by get-debian-root.sh: wait until the card named by BOOTIF= has the
# name udev gives it, before initramfs-tools' configure_networking looks it up
# by its MAC address and keeps the name it finds.
PREREQ=""
prereqs() { echo "$PREREQ"; }
case "${1-}" in prereqs) prereqs; exit 0 ;; esac

[ -n "${BOOTIF-}" ] || exit 0
# An interface named in ip= (sixth field) is taken by that name: no lookup.
field6() ( IFS=:; set -f; set -- ${IP-}; echo "${6-}" )
[ -z "$(field6)" ] || exit 0

. /scripts/functions

# 01-aa-bb-cc-dd-ee-ff to aa:bb:cc:dd:ee:ff, as configure_networking does
mac=
IFS=-
for x in ${BOOTIF#*-}; do mac="${mac:+$mac:}$x"; done
unset IFS
by_mac() {
	for d in /sys/class/net/*; do
		if [ -f "$d/address" ] && [ "$(cat "$d/address")" = "$mac" ]; then
			echo "${d##*/}"
			return 0
		fi
	done
	return 1
}
uptime_s() { read -r u _ < /proc/uptime; echo "${u%.*}"; }
nap() { sleep 0.2 2>/dev/null || sleep 1; }

# The card: up to 60 s (configure_networking keeps waiting after that).
end=$(( $(uptime_s) + 60 ))
until first=$(by_mac); do
	[ "$(uptime_s)" -lt "$end" ] || exit 0
	nap
done
# udev is done with the card when its event queue is empty: the rename, if
# any, has happened then. The pause covers the moment between the card's
# appearance in /sys and the kernel's event for it.
nap
end=$(( $(uptime_s) + 60 ))
until wait_for_udev 10; do
	if [ "$(uptime_s)" -ge "$end" ]; then
		log_warning_msg "boot interface $mac: udev still busy after 60 s; going on as $(by_mac)"
		exit 0
	fi
done
now=$(by_mac)
if [ "$now" != "$first" ]; then
	log_success_msg "boot interface $mac: $first is now $now (renamed by udev before the network is set up)"
else
	log_success_msg "boot interface $mac: $now"
fi
HOOK
chmod 755 "$r/etc/initramfs-tools/scripts/nfs-top/bootif-final-name"

# The newest kernel and initramfs under fixed names, for iPXE. Run by the
# kernel packages and by update-initramfs.
mkdir -p "$r/boot/netboot" "$r/etc/kernel/postinst.d" "$r/etc/kernel/postrm.d" "$r/etc/initramfs/post-update.d"
cat > "$r/etc/kernel/postinst.d/zz-netboot" <<'HOOK'
#!/bin/sh
# Written by get-debian-root.sh: boot/netboot/ holds the newest kernel and
# its initramfs under fixed names; iPXE loads them from there over NFS.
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

# Name servers for apt in the chroot: those of this container (the package
# systemd-resolved may have left a link to a file that exists only on a
# running system). The link is made again below.
rm -f "$r/etc/resolv.conf"
cat /etc/resolv.conf > "$r/etc/resolv.conf"
printf '#!/bin/sh\nexit 101\n' > "$r/usr/sbin/policy-rc.d"; chmod 755 "$r/usr/sbin/policy-rc.d"
chroot "$r" /usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin DEBIAN_FRONTEND=noninteractive ARCH="$ARCH" SUITE="$SUITE" KERNEL="$KERNEL" sh -eu <<'CHROOT'
apt-get -q update >/dev/null
from=
[ "$KERNEL" != backports ] || from="-t $SUITE-backports"
apt-get -q -y --no-install-recommends $from install "linux-image-$ARCH" >/dev/null
apt-get -q -y --no-install-recommends install overlayroot >/dev/null
# Wi-Fi on any machine that has it: iw (scan, link state), wpa_supplicant
# (joins WPA networks; wpa_supplicant@<interface>.service with
# /etc/wpa_supplicant/wpa_supplicant-<interface>.conf) and the regulatory
# database (without it the kernel keeps the world domain: fewer channels,
# low power)
apt-get -q -y --no-install-recommends install iw wpasupplicant wireless-regdb >/dev/null
# arm64 runs on the Raspberry Pi: the firmware of its Wi-Fi chips
# (brcmfmac43430/43455/43456 with the Pi boards' nvram files); without it
# brcmfmac stops at the firmware load and there is no wlan0
[ "$ARCH" != arm64 ] || apt-get -q -y --no-install-recommends install firmware-brcm80211 >/dev/null
/etc/kernel/postinst.d/zz-netboot
systemctl enable systemd-networkd.service systemd-resolved.service systemd-timesyncd.service >/dev/null 2>&1
apt-get clean
CHROOT
rm -f "$r/usr/sbin/policy-rc.d"
[ -f "$r/boot/netboot/vmlinuz" ] && [ -f "$r/boot/netboot/initrd.img" ] || { echo "no kernel or initramfs in boot/netboot" >&2; exit 1; }
chroot "$r" dpkg-query -W > "$dst.packages.partial"
umount "$r/proc" "$r/sys" "$r/dev/pts" "$r/dev"

# No disk: the root comes from the kernel command line
echo "# The root file system is on NFS and comes from the kernel command line." > "$r/etc/fstab"
# Network: DHCP on the wired interfaces, and never drop the address while the
# system runs (the root file system depends on it): networkd keeps the address
# the initramfs set and renews the lease. The initramfs does no DHCP of its
# own: the boot script passes iPXE's lease as a static ip=. The MAC address as
# client identity, as iPXE sends it, so the DHCP server renews that lease: the
# default (made from the machine ID) would take a second address from the
# DHCP server, and on a shared root a new one at every boot.
cat > "$r/etc/systemd/network/50-nfs-root.network" <<'NET'
# Written by get-debian-root.sh. The root file system is reached over this
# network: the address the initramfs set is kept (KeepConfiguration, also at
# shutdown) and its lease renewed by DHCP.
[Match]
Name=e*

[Network]
DHCP=ipv4
KeepConfiguration=yes

[DHCPv4]
ClientIdentifier=mac
NET
# systemd would also turn the ip= argument of the kernel command line into a
# network setup of its own (systemd-network-generator), for every interface
# no other file names: a second network port or Wi-Fi would get the same
# fixed address. The file above is the whole setup, so the generator is off.
ln -sf /dev/null "$r/etc/systemd/system/systemd-network-generator.service"
# The boot waits for one network link to be up, not for every card
mkdir -p "$r/etc/systemd/system/systemd-networkd-wait-online.service.d"
cat > "$r/etc/systemd/system/systemd-networkd-wait-online.service.d/any.conf" <<'NET'
[Service]
ExecStart=
ExecStart=/usr/lib/systemd/systemd-networkd-wait-online --any
NET
# Name servers from DHCP, through systemd-resolved
rm -f "$r/etc/resolv.conf"
ln -s ../run/systemd/resolve/stub-resolv.conf "$r/etc/resolv.conf"
# SSH for root: only with SSH_KEY_FILE. Otherwise the key comes at boot as
# the systemd credential ssh.authorized_keys.root (see the header).
if [ -f /key.pub ]; then
  mkdir -p "$r/root/.ssh"; chmod 700 "$r/root/.ssh"
  cat /key.pub > "$r/root/.ssh/authorized_keys"; chmod 600 "$r/root/.ssh/authorized_keys"
fi
if [ -n "$ROOT_PASSWORD_HASH" ]; then
  sed -i "s|^root:[^:]*:|root:$ROOT_PASSWORD_HASH:|" "$r/etc/shadow"
fi
# Empty machine ID: the system makes one, and no boot counts as a "first
# boot". D-Bus's copy, written during the installation, goes too: with
# an empty /etc/machine-id systemd takes the ID from there, and every machine
# would have the same one. No fixed hostname: it would win over the one from
# the kernel command line that names the machines on a shared root.
: > "$r/etc/machine-id"
rm -f "$r/var/lib/dbus/machine-id"
rm -f "$r/etc/hostname"
rm -rf "$r/var/lib/apt/lists"/* "$r/var/cache/apt"/*.bin
# No SSH host keys (openssh-server's package script made them): every machine
# makes its own when it boots, so no two machines share a key and no key is
# in a published root. On a shared root they are made in the RAM layer at
# every boot; on a machine's own root once, and kept. Debian's
# sshd-keygen.service (ssh-keygen -A; ssh.service pulls it in and is ordered
# after it) does it, but only on systemd's "first boot", which a root with
# an empty machine ID never has (forcing one would also run
# systemd-firstboot and apply the presets at every boot of a shared root). The drop-in lets it run at every
# boot; ssh-keygen -A makes only the keys that are missing. An empty
# Condition line resets all of the unit's conditions, so the two of Debian's
# that still apply are stated again.
rm -f "$r"/etc/ssh/ssh_host_*
[ -f "$r/usr/lib/systemd/system/sshd-keygen.service" ] || { echo "no sshd-keygen.service in the root: nothing would make the SSH host keys at boot" >&2; exit 1; }
ls "$r"/etc/systemd/system/*.target.wants/ssh.service >/dev/null 2>&1 && [ -L "$r/etc/systemd/system/ssh.service.wants/sshd-keygen.service" ] \
  || { echo "sshd-keygen.service is not wanted by an enabled ssh.service: nothing would make the SSH host keys at boot" >&2; exit 1; }
mkdir -p "$r/etc/systemd/system/sshd-keygen.service.d"
cat > "$r/etc/systemd/system/sshd-keygen.service.d/every-boot.conf" <<'KEYGEN'
# Written by get-debian-root.sh: the root has no SSH host keys; make the
# missing ones at every boot, not only on systemd's first boot. The empty
# ConditionFirstBoot= resets all conditions; Debian's other two are restated.
[Unit]
ConditionFirstBoot=
ConditionPathIsReadWrite=/etc/ssh
ConditionPathIsSymbolicLink=!/etc/ssh
KEYGEN
if ls "$r"/etc/ssh/ssh_host_* >/dev/null 2>&1; then echo "SSH host keys left in the root" >&2; exit 1; fi

# What was built, for anyone who finds the root later
cat > "$r/etc/pxe-root-build" <<INFO
# Written by get-debian-root.sh when this root was built.
SUITE=$SUITE
ARCH=$ARCH
KERNEL_SOURCE=$KERNEL
KERNEL_VERSION=$(cat "$r/boot/netboot/version")
BUILD_DATE=$(date -u +%Y-%m-%dT%H:%M:%SZ)
SOURCE=$SOURCE
INFO
chmod 644 "$r/etc/pxe-root-build"

mv "$r" "$dst"
mv "$dst.packages.partial" "$dst.packages"
echo "done: $dst ($(du -sh "$dst" | cut -f1)), kernel $(cat "$dst/boot/netboot/version"), package list $dst.packages"
EOF
