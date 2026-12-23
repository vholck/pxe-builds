#!/bin/sh
# Prepare Proxmox VE as a base disk for the iscsi image: an x86-64 machine
# (UEFI and BIOS) that runs Proxmox VE from an iSCSI disk. Run on the Docker
# host (needs only Docker), next to get-debian-iscsi-disk.sh. <data dir> is
# the parent of the iscsi/ directory mounted at /srv/iscsi; the disk is
# written to <data dir>/iscsi/base/<name>.raw.
#
#   sh get-proxmox-iscsi-disk.sh <data dir> <ssh public key file> [name]
#   ROOT_PASSWORD_HASH=$(openssl passwd -6) sh get-proxmox-iscsi-disk.sh /srv/pxe ~/.ssh/id_ed25519.pub
#
# It is Proxmox's own way for a Debian system ("Install Proxmox VE on Debian
# 13 Trixie", Proxmox wiki): get-debian-iscsi-disk.sh makes the Debian 13
# base disk (open-iscsi in the initramfs takes over iPXE's connection from the
# iBFT, systemd-networkd keeps iPXE's address, SSH for root with your key, no
# fixed hostname: the machine is named after its disk), then this script adds
# to it, in a privileged helper container (it loop-mounts the disk):
#   - Proxmox's archive key (checked against its published sha256) and the
#     pve-no-subscription repository; the Proxmox kernel instead of Debian's;
#     proxmox-ve, postfix (local mail only), chrony and open-iscsi
#   - the bridge vmbr0 for the VMs on the network card the disk is reached
#     through, made in the initramfs (below)
#   - /etc/hosts gets this machine's name and address at every boot, before
#     pve-cluster starts (Proxmox needs the node name to resolve to its
#     address, not to a loopback one)
#   - nothing of a node is in the disk: no cluster database, certificates,
#     SSH host keys, machine ID or hostname. Each copy becomes its own node
#     (named after its disk) at its first boot.
#   - your key also in /root/.ssh/authorized_keys2, and a sync right after
#     Proxmox has written its keys (below)
# DISK_SIZE (default 32G, sparse) is the disk's size; VMs and ISOs on the
# storage "local" (/var/lib/vz) are on it too. ROOT_PASSWORD_HASH (from
# "openssl passwd -6") is root's password for the web interface
# (https://<machine>:8006, realm "Linux PAM") and the console; without it,
# log in with SSH and run passwd first. SSH stays key-only.
#
# Why the bridge is made in the initramfs: the root disk is reached over the
# network card. An ifupdown2 bridge on that card (Proxmox's usual vmbr0 in
# /etc/network/interfaces) takes the card's address away while it sets up the
# bridge, and the root disk with it; boot or "Apply Configuration" hang. The
# initramfs, once the disk is mounted, makes vmbr0 with the card's MAC
# address, adds the card to it and moves the card's address and routes to
# vmbr0: one step, the iSCSI connection does not notice. It writes runtime
# systemd-networkd files for this one card (by MAC address) so that networkd
# keeps the bridge and renews iPXE's lease on vmbr0 (client identity: the
# card's MAC, as iPXE asked). Other cards stay plain DHCP cards.
# /etc/network/interfaces keeps only lo: do not add the boot card or vmbr0
# there.
#
# Why the second key file and the sync: at the first boot Proxmox moves
# /root/.ssh/authorized_keys into its cluster file system (a SQLite database,
# /var/lib/pve-cluster/config.db*), leaves a link and deletes the original,
# all without a sync. A power loss in the next half minute or so kept the link
# and lost the database's content: your key was refused from then on, and the
# node's own RSA key could be lost too. pve-iscsi-sync.service writes it all to
# the disk as soon as Proxmox is done; authorized_keys2, which sshd reads too
# and Proxmox does not touch, keeps you in if the power goes even before that.
# So a key you take out in Proxmox is still accepted until you take it out of
# /root/.ssh/authorized_keys2 as well.
#
# Then make a machine's disk from it, e.g.
#   docker exec <iscsi container> iscsi-disk copy proxmox proxmox-02-00-00-00-00-01
# and boot it with examples/iscsi-disk.ipxe (target proxmox-<mac>).
set -eu

DATA=${1:?usage: get-proxmox-iscsi-disk.sh <pxe data dir> <ssh public key file> [name]}
KEY=${2:?usage: get-proxmox-iscsi-disk.sh <pxe data dir> <ssh public key file> [name]}
NAME=${3:-proxmox}
SIZE=${DISK_SIZE:-32G}
# Container the disk is prepared in: name:tag@digest, the value of
# IMAGE_DEBIAN_TRIXIE in build.env (lint checks that the two agree)
DEBIAN_IMAGE=debian:trixie-slim@sha256:353279db7fe205451ab3aaf24621c31ce51c344b72fc8a1e9e8003dc03833747
# Proxmox's archive key for trixie and its sha256 (wiki "Install Proxmox VE
# on Debian 13 Trixie"); the same as in proxmox-build/Dockerfile.
PROXMOX_KEY_URL=https://enterprise.proxmox.com/debian/proxmox-archive-keyring-trixie.gpg
PROXMOX_KEY_SHA256=136673be77aba35dcce385b28737689ad64fd785a797e57897589aed08db6e45

HERE=$(cd "$(dirname "$0")" && pwd)
[ -f "$HERE/get-debian-iscsi-disk.sh" ] || { echo "get-debian-iscsi-disk.sh must be next to this script" >&2; exit 1; }
[ -d "$DATA" ] || { echo "no directory $DATA" >&2; exit 1; }
printf '%s' "$NAME" | grep -Eq '^[a-z0-9][a-z0-9.-]*$' \
  || { echo "invalid name '$NAME' (lower-case letters, digits, . and -)" >&2; exit 1; }
DATA=$(cd "$DATA" && pwd)
[ -e "$DATA/iscsi/base/$NAME.raw" ] && { echo "$DATA/iscsi/base/$NAME.raw exists; delete it first or give another name" >&2; exit 1; }

# 1. The Debian base disk, under a name of its own
TMPNAME=$NAME.debian-partial
rm -f "$DATA/iscsi/base/$TMPNAME.raw"
trap 'rm -f "$DATA/iscsi/base/$TMPNAME.raw"' EXIT
DISK_SIZE=$SIZE sh "$HERE/get-debian-iscsi-disk.sh" "$DATA" "$KEY" "$TMPNAME" >/dev/null

# 2. Proxmox VE on it
docker run --rm -i --privileged -v /dev:/dev -v "$DATA:/data" \
  -e NAME="$NAME" -e TMPNAME="$TMPNAME" -e OWNER="$(id -u):$(id -g)" \
  -e PROXMOX_KEY_URL="$PROXMOX_KEY_URL" -e PROXMOX_KEY_SHA256="$PROXMOX_KEY_SHA256" \
  "$DEBIAN_IMAGE" sh -eu <<'EOF'
export DEBIAN_FRONTEND=noninteractive
dir=/data/iscsi/base
tmp=$dir/$TMPNAME.raw
out=$dir/$NAME.raw

apt-get -q update >/dev/null
apt-get -q -y --no-install-recommends install curl ca-certificates fdisk util-linux >/dev/null
curl -fsSL --retry 3 -o /tmp/proxmox.gpg "$PROXMOX_KEY_URL"
echo "$PROXMOX_KEY_SHA256  /tmp/proxmox.gpg" | sha256sum -c -

loop=
cleanup() {
  umount /mnt/boot/efi /mnt/dev/pts /mnt/dev /mnt/sys /mnt/proc /mnt 2>/dev/null || true
  [ -z "$loop" ] || losetup -d "$loop" || true
}
trap cleanup EXIT
loop=$(losetup -fP --show "$tmp")
i=0
while [ ! -b "${loop}p1" ] && [ $i -lt 50 ]; do sleep 0.1; i=$((i + 1)); done
# The EFI system partition: the kernel packages update the boot loader
esp=$(sfdisk -l -o Device,Type "$loop" | awk '/EFI System/ {print $1; exit}')
mount "${loop}p1" /mnt
mount -t proc proc /mnt/proc
mount -t sysfs sys /mnt/sys
mount --bind /dev /mnt/dev
mount --bind /dev/pts /mnt/dev/pts
[ -z "$esp" ] || mount "$esp" /mnt/boot/efi
mv /mnt/etc/resolv.conf /mnt/etc/resolv.conf.get-proxmox-iscsi-disk
cat /etc/resolv.conf > /mnt/etc/resolv.conf
cp /tmp/proxmox.gpg /mnt/usr/share/keyrings/proxmox-archive-keyring.gpg
chmod 644 /mnt/usr/share/keyrings/proxmox-archive-keyring.gpg

chroot /mnt /usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin DEBIAN_FRONTEND=noninteractive \
  HOME=/root sh -eu <<'CHROOT'
# No service starts in the chroot
printf '#!/bin/sh\nexit 101\n' > /usr/sbin/policy-rc.d
chmod 755 /usr/sbin/policy-rc.d

cat > /etc/apt/sources.list.d/pve.sources <<'SRC'
Types: deb
URIs: http://download.proxmox.com/debian/pve
Suites: trixie
Components: pve-no-subscription
Signed-By: /usr/share/keyrings/proxmox-archive-keyring.gpg
SRC
# The hostname the packages see while they are configured; removed below
echo "127.0.1.1 pve-base-build" >> /etc/hosts
echo "postfix postfix/main_mailer_type select Local only" | debconf-set-selections
echo "postfix postfix/mailname string localhost" | debconf-set-selections

apt-get -q update >/dev/null
apt-get -q -y -o Dpkg::Use-Pty=0 full-upgrade >/dev/null
echo "[get-proxmox-iscsi-disk] Proxmox kernel"
apt-get -q -y -o Dpkg::Use-Pty=0 install proxmox-default-kernel >/dev/null
echo "[get-proxmox-iscsi-disk] proxmox-ve"
apt-get -q -y -o Dpkg::Use-Pty=0 install proxmox-ve postfix chrony open-iscsi iproute2 >/dev/null
# Debian's kernel goes (the wiki's step); os-prober would list other disks
old=$(dpkg-query -W -f='${db:Status-Status} ${Package}\n' 'linux-image-*' os-prober 2>/dev/null \
  | sed -n 's/^installed //p')
[ -z "$old" ] || apt-get -q -y -o Dpkg::Use-Pty=0 purge $old >/dev/null
dpkg-query -W -f='${db:Status-Status} ${Package}\n' 'linux-image-*' 2>/dev/null | grep -q '^installed ' \
  && { echo "a Debian kernel is still installed" >&2; exit 1; }
# The boot loader once more, now with Proxmox's GRUB settings: its signed
# grubx64.efi reads its grub.cfg from EFI/proxmox/ (the packages installed it
# under the Debian name before proxmox-ve set GRUB_DISTRIBUTOR, and UEFI
# stopped at the grub prompt); --removable for EFI/BOOT/, which a machine
# without a boot entry starts (no NVRAM entry is written). The menu without
# the purged Debian kernel.
if [ -d /boot/efi/EFI ]; then
  grub-install --target=x86_64-efi --efi-directory=/boot/efi --no-nvram >/dev/null 2>&1
  grub-install --target=x86_64-efi --efi-directory=/boot/efi --no-nvram --removable >/dev/null 2>&1
  [ -f /boot/efi/EFI/proxmox/grub.cfg ] || { echo "no EFI/proxmox/grub.cfg" >&2; exit 1; }
fi
update-grub >/dev/null 2>&1
grep -q 'vmlinuz-[0-9.-]*-pve' /boot/grub/grub.cfg || { echo "no Proxmox kernel in grub.cfg" >&2; exit 1; }
grep -q 'deb13-amd64' /boot/grub/grub.cfg && { echo "Debian kernel still in grub.cfg" >&2; exit 1; }
# Repositories that need a subscription stay off (apt update fails on them)
for f in /etc/apt/sources.list.d/*.sources; do
  grep -q 'enterprise.proxmox.com' "$f" || continue
  grep -q '^Enabled:' "$f" || echo "Enabled: no" >> "$f"
done

# vmbr0 in the initramfs (see the header): iproute2 and the bridge module
cat > /etc/initramfs-tools/hooks/iscsi-bridge <<'HOOK'
#!/bin/sh
# Written by get-proxmox-iscsi-disk.sh: ip and the bridge driver for
# scripts/local-bottom/iscsi-bridge
PREREQ=""
prereqs() { echo "$PREREQ"; }
case "$1" in prereqs) prereqs; exit 0 ;; esac
. /usr/share/initramfs-tools/hook-functions
copy_exec /usr/sbin/ip /sbin
manual_add_modules bridge
HOOK
chmod 755 /etc/initramfs-tools/hooks/iscsi-bridge
cat > /etc/initramfs-tools/scripts/local-bottom/iscsi-bridge <<'SCRIPT'
#!/bin/sh
# Written by get-proxmox-iscsi-disk.sh: the bridge vmbr0 on the network card
# the root disk is reached through. Made here, with the disk mounted, in one
# step: the card's address and routes move to vmbr0 and the iSCSI connection
# goes on. systemd-networkd gets runtime files for this card so it keeps the
# bridge. Plain sh: the initramfs may have no busybox.
PREREQ=""
prereqs() { echo "$PREREQ"; }
case "$1" in prereqs) prereqs; exit 0 ;; esac

BR=vmbr0
[ -e /sys/class/net/$BR ] && exit 0
# The card in the iBFT that iPXE left: by MAC address
mac=
for f in /sys/firmware/ibft/ethernet*/mac; do
  [ -r "$f" ] || continue
  read -r mac < "$f" || continue
  break
done
[ -n "$mac" ] || exit 0
card=
for d in /sys/class/net/*; do
  [ -r "$d/address" ] || continue
  read -r a < "$d/address"
  [ "$a" = "$mac" ] && { card=${d##*/}; break; }
done
[ -n "$card" ] || { echo "iscsi-bridge: no card with $mac" >&2; exit 0; }

modprobe bridge 2>/dev/null || true
ip link add $BR type bridge forward_delay 0 stp_state 0 || exit 0
ip link set $BR address "$mac"
ip link set $BR up
addrs=$(ip -4 -o addr show dev "$card" scope global)
routes=$(ip -4 route show dev "$card")
ip link set "$card" master $BR
echo "$addrs" | while read -r _ _ _ cidr rest; do
  [ -n "$cidr" ] || continue
  ip addr add "$cidr" brd + dev $BR
  ip addr del "$cidr" dev "$card"
done
echo "$routes" | while read -r route; do
  set -- $route
  # "default via G proto P ...": keep destination and gateway; the routes of
  # the card's own networks come back with the address
  [ "${2:-}" = via ] || continue
  ip route replace "$1" via "$3" dev $BR
done
echo "iscsi-bridge: $card ($mac) in $BR"

# For systemd-networkd in the system (/run moves into the root)
mkdir -p /run/systemd/network
cat > /run/systemd/network/10-iscsi-bridge-port.network <<NET
# Written at boot by the initramfs (iscsi-bridge): the card of the root disk
# is a port of $BR, made there. networkd leaves it alone: with Bridge=$BR it
# would take the card out (it adds cards only to bridges of its own .netdev
# files), and the root disk with it.
[Match]
MACAddress=$mac
Type=ether

[Link]
Unmanaged=yes
NET
cat > /run/systemd/network/10-iscsi-bridge.network <<NET
# Written at boot by the initramfs (iscsi-bridge): $BR keeps iPXE's address
# (the root disk is reached through it) and renews the lease with the card's
# MAC address as client identity, as iPXE asked.
[Match]
Name=$BR

[Network]
DHCP=ipv4
KeepConfiguration=yes

[DHCPv4]
ClientIdentifier=mac
NET
exit 0
SCRIPT
chmod 755 /etc/initramfs-tools/scripts/local-bottom/iscsi-bridge

# At every boot, before pve-cluster: this node's name and address in
# /etc/hosts, and vmbr0 in /etc/network/interfaces so that Proxmox lists it
cat > /usr/local/sbin/pve-iscsi-node <<'NODE'
#!/bin/sh
# Written by get-proxmox-iscsi-disk.sh, run at every boot before pve-cluster
# (pve-iscsi-node.service):
#  - /etc/hosts: this machine's name and address (Proxmox VE needs the node
#    name to resolve to the node's address); one marked line, replaced
#  - /etc/network/interfaces: vmbr0, the bridge the initramfs made on the
#    card of the root disk, so that Proxmox lists it for VMs. Without "auto"
#    and with method manual: ifupdown2 (boot, ifreload -a, "Apply
#    Configuration") never sets it up or takes it down; systemd-networkd
#    holds its address. Any vmbr0 stanza and "auto vmbr0" are replaced by
#    this one, with this machine's card (Proxmox rewrites the file, so no
#    markers).
#  - root's own SSH key pair, when a power loss in the first boot left it
#    empty: an empty private key removes the pair, so that Proxmox makes a new
#    one (it does so only when the files are missing); an empty public key is
#    made again from the private one
#
# A file is replaced only when it changes, and is on the disk before it takes
# the old one's place: a power loss would otherwise leave NUL bytes in it. The
# NUL bytes that an earlier version of this script left are taken out. The
# temporary files have fixed names: the next run overwrites what a power loss
# left of them.
set -eu
put() { # temporary file, file
  if cmp -s "$1" "$2"; then rm -f "$1"; return; fi
  chmod 644 "$1"
  sync "$1"
  mv "$1" "$2"
  sync "$(dirname "$2")"
}
k=/root/.ssh/id_rsa
if [ -f $k ] && [ ! -s $k ]; then
  echo "$k is empty: removing root's key pair, Proxmox makes a new one"
  rm -f $k $k.pub
elif [ -s $k ] && [ -f $k.pub ] && [ ! -s $k.pub ]; then
  if ssh-keygen -y -P '' -f $k > $k.pub.tmp; then
    echo "$k.pub is empty: made again from $k"
    put $k.pub.tmp $k.pub
  else
    echo "$k.pub is empty and cannot be made from $k" >&2
    rm -f $k.pub.tmp
  fi
fi
name=$(hostname)
addr=
i=0
while [ -z "$addr" ] && [ $i -lt 60 ]; do
  addr=$(ip -4 -o route get 192.0.2.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p')
  [ -n "$addr" ] || { sleep 1; i=$((i + 1)); }
done
[ -n "$addr" ] || { echo "no IPv4 address" >&2; exit 1; }
tmp=/etc/hosts.pve-iscsi-node
# No pipes here: a read error must end the script, not empty the file
tr -d '\0' < /etc/hosts > "$tmp.in"
grep -v ' # pve-iscsi-node$' "$tmp.in" > "$tmp" || [ $? -eq 1 ]
rm -f "$tmp.in"
echo "$addr $name # pve-iscsi-node" >> "$tmp"
put "$tmp" /etc/hosts
echo "$name is $addr"

[ -d /sys/class/net/vmbr0/brif ] || exit 0
ports=$(ls /sys/class/net/vmbr0/brif | tr '\n' ' ')
ports=${ports% }
[ -n "$ports" ] || exit 0
f=/etc/network/interfaces
tmp=$f.pve-iscsi-node
tr -d '\0' < "$f" > "$tmp.in"
awk '
  # blank lines only between stanzas, none at the end (no growth per boot)
  function emit(line) { while (blank > 0) { print ""; blank-- } print line }
  /^[ \t]*$/ { if (!skip) blank++; next }
  /^iface[ \t]+vmbr0[ \t]/ { skip = 1; next }
  /^[^ \t#]/ { skip = 0 }
  skip { next }
  /^(auto|allow-hotplug)[ \t]/ {
    out = ""
    for (i = 2; i <= NF; i++) if ($i != "vmbr0") out = out " " $i
    if (out != "") emit($1 out)
    next
  }
  { emit($0) }
' "$tmp.in" > "$tmp"
rm -f "$tmp.in"
cat >> "$tmp" <<IFACE

iface vmbr0 inet manual
	bridge-ports $ports
	bridge-stp off
	bridge-fd 0
#Bridge on the card of the iSCSI root disk, made at boot; address by DHCP (systemd-networkd). Do not change it or set it to autostart.
IFACE
put "$tmp" "$f"
echo "vmbr0 on $ports"
NODE
chmod 755 /usr/local/sbin/pve-iscsi-node
cat > /etc/systemd/system/pve-iscsi-node.service <<'UNIT'
[Unit]
Description=Node name, address and vmbr0 for Proxmox VE on an iSCSI disk
After=network-online.target
Wants=network-online.target
Before=pve-cluster.service

[Service]
Type=oneshot
ExecStart=/usr/local/sbin/pve-iscsi-node

[Install]
WantedBy=pve-cluster.service
UNIT
systemctl enable pve-iscsi-node.service >/dev/null 2>&1

# The keys survive a power loss in the first boot (see the header).
# The owner's key a second time, in the other file sshd reads by default
/usr/sbin/sshd -G | grep -qi '^authorizedkeysfile .*\.ssh/authorized_keys2' \
  || { echo "sshd does not read .ssh/authorized_keys2 in this image" >&2; exit 1; }
{
  echo "# Written by get-proxmox-iscsi-disk.sh: the key this disk was made with."
  echo "# sshd reads this file besides authorized_keys, which Proxmox VE moves into"
  echo "# /etc/pve/priv/. To revoke the key, remove it in both."
  cat /root/.ssh/authorized_keys
} > /root/.ssh/authorized_keys2
chmod 600 /root/.ssh/authorized_keys2
# The sync, started by pveproxy.service once its "pvecm updatecerts" is done
grep -q '^ExecStartPre=.*pvecm updatecerts' /usr/lib/systemd/system/pveproxy.service \
  || { echo "pveproxy.service does not run pvecm updatecerts: pve-iscsi-sync.service has no trigger" >&2; exit 1; }
cat > /etc/systemd/system/pve-iscsi-sync.service <<'UNIT'
# Written by get-proxmox-iscsi-disk.sh. "pvecm updatecerts" (run by
# pveproxy.service) makes root's SSH key, moves root's authorized_keys into
# the cluster database and deletes the original, without a sync. This writes
# the file systems of both to the disk. Only those: a sync of everything can
# hang on a network storage that does not answer.
[Unit]
Description=Write root's SSH keys and the Proxmox VE cluster database to the disk

[Service]
Type=oneshot
ExecStart=/usr/bin/sync --file-system /var/lib/pve-cluster /root/.ssh
UNIT
mkdir -p /etc/systemd/system/pveproxy.service.d
cat > /etc/systemd/system/pveproxy.service.d/iscsi-sync.conf <<'UNIT'
# Written by get-proxmox-iscsi-disk.sh: runs after pveproxy.service's own
# ExecStartPre= line (pvecm updatecerts). Not a unit with
# After=pveproxy.service: at the first boot that one is not up until its
# ExecStartPost= (pveupdate, downloads) is through. --no-block: a slow disk
# does not hold up pveproxy.
[Service]
ExecStartPre=-/usr/bin/systemctl --no-block start pve-iscsi-sync.service
UNIT

# Nothing of a node in the base: each copy makes its own at the first boot
sed -i '/ pve-base-build$/d' /etc/hosts
rm -rf /var/lib/pve-cluster/* /var/lib/pve-manager/* /var/lib/rrdcached/db/*
find /etc/pve -mindepth 1 -delete 2>/dev/null || true
rm -f /root/.ssh/id_rsa /root/.ssh/id_rsa.pub /root/.ssh/known_hosts /etc/ssh/ssh_host_* /etc/hostname
: > /etc/machine-id
rm -f /var/lib/dbus/machine-id
rm -f /usr/sbin/policy-rc.d

update-initramfs -u -k all 2>&1 | tail -1
# What the initramfs needs: the drivers (as modules in it, or built into the
# kernel) and the two scripts
for i in /boot/initrd.img-*; do
  v=${i#/boot/initrd.img-}
  lsinitramfs "$i" > /tmp/initrd.list
  for m in iscsi_ibft iscsi_tcp bridge; do
    grep -q "/$m\.ko" /tmp/initrd.list && continue
    grep -q "/$m\.ko\$" "/lib/modules/$v/modules.builtin" && continue
    echo "$m missing in $i" >&2; exit 1
  done
  for s in local-bottom/iscsi-bridge local-bottom/iscsi-hostname; do
    grep -q "scripts/$s\$" /tmp/initrd.list || { echo "$s missing in $i" >&2; exit 1; }
  done
  grep -q 'sbin/ip$' /tmp/initrd.list || { echo "ip missing in $i" >&2; exit 1; }
done
rm -f /tmp/initrd.list
dpkg-query -W -f='${Package} ${Version}\n' proxmox-ve pve-manager proxmox-default-kernel open-iscsi
apt-get clean
CHROOT

rm -f /mnt/etc/resolv.conf
mv /mnt/etc/resolv.conf.get-proxmox-iscsi-disk /mnt/etc/resolv.conf
fstrim /mnt || true
cleanup
loop=
trap - EXIT
chown "$OWNER" "$tmp"
mv "$tmp" "$out"
echo "[get-proxmox-iscsi-disk] $out: $(du -h --apparent-size "$out" | cut -f1), $(du -h "$out" | cut -f1) used"
EOF
trap - EXIT
echo "next: docker exec <iscsi container> iscsi-disk copy $NAME <machine>, e.g. $NAME-<mac with hyphens>"
