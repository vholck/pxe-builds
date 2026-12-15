#!/bin/sh
# Checks a root built by get-debian-root.sh before it is published:
#
#   sh check-root.sh <root dir> <arch>          (arch: arm64 or amd64)
#
# Run as root (the root's files belong to root). Checks:
#   - boot/netboot/vmlinuz and boot/netboot/initrd.img exist
#   - the initramfs holds the NFS client (nfs, nfsv3), overlay, and the
#     network drivers of every machine the root is for:
#       arm64: genet (Pi 4; the module of the bcmgenet driver), smsc95xx and lan78xx (Pi 3), and for the
#              Pi 5 macb and rp1_pci when the kernel has them
#       amd64: e1000, e1000e, r8169, igb, virtio_net
#     A driver built into the kernel (modules.builtin) counts as present.
#   - the initramfs holds scripts/nfs-top/bootif-final-name (waits for the
#     boot interface's final name before initramfs-tools looks it up)
#   - systemd-timesyncd is installed and enabled (the clock of a machine
#     without a battery-backed one)
#   - /etc/machine-id is empty, /var/lib/dbus/machine-id and /etc/hostname
#     do not exist, and there is no /root/.ssh/authorized_keys
# The initramfs is listed with lsinitramfs: the host's when it has one,
# otherwise the root's own in a chroot (needs a host of the root's
# architecture, or QEMU registered for it).
# Exits non-zero with the list of what failed.
set -eu

ROOT=${1:?usage: check-root.sh <root dir> <arch>}
ARCH=${2:?usage: check-root.sh <root dir> <arch>}
ROOT=${ROOT%/}

case "$ARCH" in
  arm64)
    required="nfs nfsv3 overlay genet smsc95xx lan78xx"
    # Pi 5 Ethernet: needed when the kernel has the driver at all (the MSI
    # controller of the PCIe link to the RP1 too: rp1_pci fails without it)
    optional="macb rp1_pci irq_bcm2712_mip" ;;
  amd64)
    required="nfs nfsv3 overlay e1000 e1000e r8169 igb virtio_net"
    optional="" ;;
  *) echo "arch must be arm64 or amd64" >&2; exit 2 ;;
esac

failed=
fail() { failed="$failed
  - $*"; }
ok() { echo "ok:   $*"; }

[ -d "$ROOT" ] || { echo "no directory $ROOT" >&2; exit 2; }

for f in boot/netboot/vmlinuz boot/netboot/initrd.img; do
  if [ -f "$ROOT/$f" ]; then ok "$f"; else fail "$f missing"; fi
done

# Kernel version and its module lists (usr/lib on merged-/usr systems)
kver=$(cat "$ROOT/boot/netboot/version" 2>/dev/null || true)
moddir=
for d in "$ROOT/usr/lib/modules/$kver" "$ROOT/lib/modules/$kver"; do
  [ -n "$kver" ] && [ -d "$d" ] && { moddir=$d; break; }
done
if [ -n "$moddir" ]; then ok "kernel $kver ($moddir)"; else fail "no module directory for kernel '$kver' (boot/netboot/version)"; fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# Module names as the kernel uses them: basename, no .ko suffix, - and _ the
# same
norm() { sed -e 's|.*/||' -e 's/\.ko\(\.[a-z]*\)\{0,1\}$//' -e 's/-/_/g' | sort -u; }

if [ -f "$ROOT/boot/netboot/initrd.img" ]; then
  if command -v lsinitramfs >/dev/null 2>&1; then
    lsinitramfs "$ROOT/boot/netboot/initrd.img" > "$tmp/list" || fail "lsinitramfs failed on boot/netboot/initrd.img"
  else
    chroot "$ROOT" /usr/bin/lsinitramfs /boot/netboot/initrd.img > "$tmp/list" || fail "lsinitramfs (in the root) failed on boot/netboot/initrd.img"
  fi
  grep '\.ko\(\.[a-z]*\)\{0,1\}$' "$tmp/list" | norm > "$tmp/initramfs" || true
  ok "initramfs lists $(wc -l < "$tmp/initramfs") modules"
else
  : > "$tmp/initramfs"
fi
: > "$tmp/builtin"; : > "$tmp/kernel"
if [ -n "$moddir" ]; then
  [ ! -f "$moddir/modules.builtin" ] || norm < "$moddir/modules.builtin" > "$tmp/builtin"
  find "$moddir" -name '*.ko*' | norm > "$tmp/kernel"
fi

has() { grep -qxF "$1" "$2"; }
for m in $required; do
  if has "$m" "$tmp/initramfs"; then ok "initramfs has $m"
  elif has "$m" "$tmp/builtin"; then ok "$m built into the kernel"
  else fail "initramfs lacks $m"; fi
done
if grep -q '\(^\|/\)scripts/nfs-top/bootif-final-name$' "$tmp/list" 2>/dev/null; then ok "initramfs has scripts/nfs-top/bootif-final-name"
else fail "initramfs lacks scripts/nfs-top/bootif-final-name (boot interface renamed after the lookup)"; fi
for m in $optional; do
  if has "$m" "$tmp/initramfs"; then ok "initramfs has $m"
  elif has "$m" "$tmp/builtin"; then ok "$m built into the kernel"
  elif has "$m" "$tmp/kernel"; then fail "initramfs lacks $m (the kernel has it)"
  else echo "warn: kernel $kver has no $m; the machines that need it get no network"; fi
done

for f in usr/sbin/iw usr/sbin/wpa_supplicant; do
  if [ -x "$ROOT/$f" ]; then ok "/$f present"; else fail "/$f missing (Wi-Fi tools)"; fi
done
if ls "$ROOT"/usr/lib/firmware/regulatory.db* >/dev/null 2>&1 || ls "$ROOT"/lib/firmware/regulatory.db* >/dev/null 2>&1; then ok "regulatory.db present"
else fail "regulatory.db missing (wireless-regdb)"; fi

# Time service: the program, and the link "systemctl enable" makes
if [ -x "$ROOT/usr/lib/systemd/systemd-timesyncd" ]; then ok "systemd-timesyncd present"
else fail "systemd-timesyncd missing (no time service: the clock of a machine without a battery stays wrong)"; fi
if [ -L "$ROOT/etc/systemd/system/sysinit.target.wants/systemd-timesyncd.service" ]; then ok "systemd-timesyncd enabled"
else fail "systemd-timesyncd not enabled (no etc/systemd/system/sysinit.target.wants/systemd-timesyncd.service)"; fi

if [ -f "$ROOT/etc/machine-id" ] && [ ! -s "$ROOT/etc/machine-id" ]; then ok "/etc/machine-id empty"
else fail "/etc/machine-id missing or not empty"; fi
for f in var/lib/dbus/machine-id etc/hostname root/.ssh/authorized_keys; do
  if [ -e "$ROOT/$f" ] || [ -L "$ROOT/$f" ]; then fail "/$f exists"; else ok "no /$f"; fi
done

if [ -n "$failed" ]; then
  echo "check-root: $ROOT ($ARCH) FAILED:$failed" >&2
  exit 1
fi
echo "check-root: $ROOT ($ARCH) passed"
