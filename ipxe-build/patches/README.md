# iPXE source patches

Applied by [build-ipxe.sh](../build-ipxe.sh) in name order to the iPXE commit pinned by `IPXE_REF` ([build.env](../../build.env)), before anything is compiled. Every iPXE binary built here gets them. A patch that no longer applies fails the build. The names of the applied patches are recorded in `build-info/ipxe/patches` in the TFTP root.

Create a patch with `git diff` in a checkout of iPXE at `IPXE_REF` (with `core.autocrlf=false`, so the patch keeps iPXE's LF line endings). `.gitattributes` marks `*.patch` as `-text`, so git never changes them.

Existing work and when each patch can go: [UPSTREAM-TRACKING.md](../../UPSTREAM-TRACKING.md). Why each one exists: [UPSTREAM.md](../../UPSTREAM.md).

## `0001-fdt-carry-over-mac-and-console-from-firmware-tree.patch`

A device tree loaded with iPXE's `fdt` command (for example the upstream Linux tree an OS expects) knows nothing about the board it runs on. iPXE passed it on as it was. On a Raspberry Pi 4 Linux then gave the Ethernet port a random MAC address, so the board lost its DHCP reservation, its Matchbox group and its `ipxe/hosts/<mac>.ipxe` script once Linux was up.

The patch copies three things from the firmware's own tree (the system tree iPXE was started with) into the loaded one, when the loaded tree has the same node:

- `local-mac-address` of aliases `ethernet0` and `wifi0`, unless the firmware's value is missing or all zeros (on a Pi 5 the firmware has the board's Wi-Fi MAC; without it Linux used the nvram file's address, the same on every Pi 5);
- the absence of `/chosen/stdout-path`: when the firmware removed it (because a display is the main console, `CONSOLE_MAIN=auto`), it is removed from the loaded tree too, so the firmware's console choice holds for every tree;
- how the secondary CPUs are started, when the firmware provides PSCI: the properties of the `/psci` node (the node is created if the loaded tree has none) and `enable-method` of every CPU node under `/cpus`. The upstream Raspberry Pi 3 and 4 trees say `spin-table`, which only the Pi firmware's built-in stub serves. Behind Trusted Firmware-A (inside the Pi 4 UEFI image, for example) nothing answers a spin-table start: Linux ran on one CPU and logged `CPU1: failed to come online`. Nothing is copied when the firmware's tree has no `/psci` node.

Nothing changes when no `fdt` image is loaded: iPXE then passes the firmware's tree, as before.

The CPU start method was tested on a Raspberry Pi 4 (2026-11-29), Fedora CoreOS 45 live (Linux 7.2) with the upstream `bcm2711-rpi-4-b.dtb` loaded by `fdt`:

- UEFI (Trusted Firmware-A inside the image, firmware tree with `/psci`): without the copy Linux started one CPU of four; with it four, `enable-method = "psci"` on each, `/psci` with `arm,psci-1.0` and `smc`, `psci: PSCIv1.1 detected in firmware`. MAC, console, Ethernet and HDMI as before.
- U-Boot behind the Pi firmware's built-in stub (firmware tree without `/psci`): nothing copied, `spin-table` kept, four CPUs, as before.

This copy leaves the rest of a spin-table tree as it was: `cpu-release-addr` in the CPU nodes, the 4 KiB `/memreserve/` at 0, and no reservation of Trusted Firmware-A's memory. Under U-Boot, rpi-uboot-build's patch `0014` completes it: a tree loaded with `fdt` reaches U-Boot through patch `0002` after this copy, and U-Boot, seeing the `cpu-release-addr` left behind, adds the firmware tree's `atf@0` reservation and removes the `/memreserve/` (it would also copy `/psci` and `enable-method`, which are already there). The copy here is still what serves UEFI firmware, which has no fixup protocol.

## `0002-efi-fdt-apply-firmware-dt-fixup-protocol.patch`

When the firmware provides the EFI Device Tree Fixup Protocol (U-Boot does; EDK2 on the Pi does not), iPXE hands a tree loaded with `fdt` to it before installing it, with "apply fixups" and "reserve memory". The firmware then applies to that tree everything it applies to its own: MAC addresses, board revision and serial number, memory, and our U-Boot console rule (patch `0007` of rpi-uboot-build). systemd-boot, OpenBSD's EFI loader, efibootguard and Ubuntu's stubble do the same; iPXE did not call it. Patch 0001 still covers firmware without the protocol.

Tested on a Raspberry Pi 4 (2026-11-22), Fedora CoreOS 45 live with the upstream `bcm2711-rpi-4-b.dtb` loaded by `fdt`:

- U-Boot: iPXE logged the MAC copy and `fixed up by firmware`; Linux reported `Raspberry Pi 4 Model B Rev 1.5` (the revision comes from U-Boot's fixup; without the patch it was `Raspberry Pi 4 Model B`), no random MAC, the board answered on its reserved address, console on `ttyS1`.
- UEFI: MAC copied, no random MAC, reserved address; no fixup protocol, as expected.

## `0003-nfs-wait-for-nfs-connection-before-lookup.patch`

iPXE's NFS client asks the portmapper for the MOUNT port, connects to mountd, and at the same time asks the portmapper for the NFS port; it opens the NFS connection only when that answer arrives. When the MOUNT reply came first, `nfs_step()` sent the first LOOKUP at once: the NFS interface was still unconnected, reports an unlimited window, and the LOOKUP went nowhere. The download failed with `Error 0x420e2001` (EPIPE from `xfer_deliver()`), seen once on 2026-11-23 loading a kernel from a layered NFS root (issue #6).

The patch makes `nfs_step()` wait until the portmapper is done and the NFS connection is open; the connection's window change calls it again.

Tested 2026-11-25 in the x86 BIOS VM (`undionly.kpxe`), five `imgfetch nfs://192.168.1.202/ro/debian/boot/netboot/version` in a row, with portmapper replies (TCP source port 111) delayed by 400 ms on the VM's tap (`tc netem`): without the patch 5 of 5 failed with `0x420e2001`, with it 5 of 5 fetched, also at 1500 ms, and the 12 MB Debian kernel loaded twice at 400 ms. UEFI and arm64 builds compile the same code but were not run against the delay. Without the delay both builds fetched all five.

## `0004-efi-do-not-halt-the-cpu-under-u-boot.patch`

Whenever iPXE waits (for a key, a packet, a timer), its UEFI builds halt the CPU until the next interrupt (`efi_cpu_nap()`, `wfi` on arm64, `hlt` on x86). UEFI firmware has a timer interrupt that ends the halt. U-Boot's UEFI implementation has no interrupts at all (it polls its timer events), so the CPU never wakes: iPXE draws its menu or prompt and freezes there, with no output, no network and no answer to a key, until the power is cycled.

iPXE's answer is a second build with the option `NAP_NULL`, which never halts. This repository had one, `snponly-arm64-rpi.efi`, for the Pis under U-Boot. That left a hole: a DHCP server that names the normal arm64 binary to iPXE (one that does not know this build's user class, and gives every ARM64 UEFI client `snponly-arm64.efi`) made the first iPXE load the second, which froze the board at the menu.

The patch makes `efi_cpu_nap()` look at the firmware vendor in the EFI system table once: when it is `Das U-Boot` (U-Boot's name for itself on every architecture), iPXE does not halt. Under any other firmware it halts as before. So one arm64 build serves UEFI firmware and U-Boot; `snponly-arm64-rpi.efi` is now a copy of `snponly-arm64.efi`, kept under the file name compiled into U-Boot. The x86-64 UEFI build gets the same check.

Tested 2026-12-09 on a Raspberry Pi 3B from a build of this tree (iPXE `b847e5f`, U-Boot 2026.10):

- Before, with the two separate builds: `chain tftp://${next-server}/ipxe/snponly-arm64.efi` from the iPXE shell under U-Boot showed the menu and took no key.
- With the patch, under U-Boot: U-Boot loads the patched build as `snponly-arm64-rpi.efi` (the first run of that build with the idle halt compiled in), menu, shell, Debian and Raspberry Pi OS boot as before; the chained `snponly-arm64.efi` shows its menu after 11 s, counts its timeout down, takes keys and opens its shell. A DHCP server set to name `ipxe/snponly-arm64.efi` or `ipxe/snponly-arm64-rpi.efi` to this board's iPXE: the second iPXE runs its menu to the timeout and then leaves with the message that the server names its own file again (no freeze).
- Under the UEFI firmware (EDK2): the same checks pass. The halt is still compiled in and taken there; that the CPU really sleeps was not measured (the power drawn while idle was not compared).
- x86 BIOS and x86-64 UEFI in QEMU (SeaBIOS, OVMF): 22 boot cases pass. x86 under U-Boot was not run.
- Raspberry Pi 4 and 5: not run; the patch has no board-specific code.

## `0005-ntp-timeout-option.patch`

The `ntp` command waits for its server as long as iPXE's retry timer runs: requests at 0, 1, 3 and 7 s, given up at 15 s (`NTP_MIN_TIMEOUT` and `NTP_MAX_TIMEOUT` in `src/include/ipxe/ntp.h`, and the doubling of the timer). There is no option and no build setting for it, so a script that asks several servers in turn loses 15 s for each one that does not answer, on every boot.

The patch adds the option `--timeout <milliseconds>` (`-t`), read by the same parser as in `ping`, `ifconf`, `chain` and other commands, and hands it to `monojob_wait()`, which the command already waits in and which already takes a timeout. The time counts from the start of the command, so a DNS server that does not answer is covered as well. Without the option nothing changes. The embedded script gives each server 3 s ([The clock](../README.md#the-clock)).

Tested 2026-12-23 in QEMU, from the end of DHCP to the next script. "Before" is the same script without the option:

| Case | Firmware | Before | With the patch |
|---|---|---|---|
| option 42 names a server that answers | x86 BIOS (`ipxe.kpxe`) | 0.1 s | 0.1 s |
| option 42 names a server that does not answer, the next one answers | x86 BIOS | 15.3 s | 3.0 s |
| no option 42, `time.cloudflare.com` does not answer, the next one answers | x86 BIOS | 15.3 s | 3.1 s |
| no option 42, no server answers | x86 BIOS | 45.8 s | 9.0 s |
| option 42 names a server, no server answers (four asked) | x86 BIOS | not measured | 12.0 s |
| no option 42, the DNS server does not answer | x86 BIOS | 48.2 s | 9.0 s |
| option 42 names a server that answers | x86-64 UEFI (`snponly-x86_64.efi`) | not measured | under 0.1 s |
| no option 42, `time.cloudflare.com` does not answer, the next one answers | x86-64 UEFI | not measured | 3.0 s |
| no option 42, no server answers | x86-64 UEFI | not measured | 8.8 s |

In the same build `ntp` without the option still gave up after 15.2 s (x86 BIOS), with its requests at 0, 1, 3 and 7 s.

arm64 builds the same code; it was not run for this table. `undionly.kpxe`: built, not run.
