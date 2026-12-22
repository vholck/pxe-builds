# Source patches

Patch files for U-Boot, applied by `build.sh` before the build: `*.patch` in this directory for every model, then `<model>/*.patch` (for example `rpi5/`) for that model only, each in file name order. `build.sh` uses `git apply --check`: a patch that no longer applies fails the build instead of being skipped silently.

Create a patch with `git diff` inside `/build/u-boot` of the build image, at the U-Boot release pinned by `UBOOT_TAG` and `UBOOT_COMMIT` in [build.env](../../build.env). `.gitattributes` marks `*.patch` as `-text` so git never converts their line endings.

## Current patches

### `0001-bcmgenet-clear-ID_MODE_DIS-for-rgmii-rxid.patch`

Fixes transmit on the Pi 4's GENET network controller. U-Boot set `ID_MODE_DIS` for both `rgmii` and `rgmii-rxid`; for `rgmii-rxid` it must be cleared, otherwise the PHY drops every transmitted frame at 1 Gbit/s and DHCP never gets an answer. Full analysis in [../GENET-TX-FIX.md](../GENET-TX-FIX.md).

### `0002-rpi-keep-discovered_ram_size-out-of-bss.patch`

Ours, and needed on every model with U-Boot v2026.10. That version added a variable, `discovered_ram_size`, that the Raspberry Pi board code writes before U-Boot relocates itself. At that point the variable's storage overlaps the relocation table, so the write destroys one relocation entry and one pointer in the running U-Boot keeps its old address. Which pointer depends on the build.

In the Pi 5 build it was a list head in the EFI code: starting an EFI program then wrote a pointer into the file just loaded at `kernel_addr_r`, and iPXE crashed with an undefined instruction as soon as it configured the network. The patch moves the variable out of the overlapping area. Not fixed upstream when written (checked on `master`, 2026-11-17). Drop it when upstream fixes it.

### `0003-mmc-bcm2835-skip-the-sdio-wifi-slot.patch`

Ours. Saves about 3 seconds of every Pi 4 boot. The Pi 3 and Pi 4 have a second SD controller, `mmcnr@7e300000`, that is wired to the on-board WiFi chip. U-Boot treated it as a card slot, and when it scans the disks before starting iPXE it tried to find a card there: on a Pi 4 that printed `Timeout waiting for cmd & data inhibit` and `mmc1 busy timeout increasing to: ...` and took 3.3 s (measured on serial). The patch makes the driver leave a slot alone that holds no storage: one the device tree marks `non-removable` and that has a child node other than a storage card (`mmc-card`), which is how an SDIO function such as the WiFi chip is described. The real card slot (`mmc@7e340000` on the Pi 4, `mmc@7e202000` on the Pi 3) and a soldered eMMC are not touched. Upstream has no handling for SDIO-only slots. Not tested with an SD card inserted.

### `0004-bootp-use-the-dhcp-server-when-no-proxydhcp-answers.patch`

Ours. Removes a dependency on ProxyDHCP. The build enables `SERVERIP_FROM_PROXYDHCP`, which a network with a ProxyDHCP server (such as dnsmasq) needs: the router hands out addresses and the ProxyDHCP server names the boot server in a separate answer. With that option upstream U-Boot takes the boot server only from a ProxyDHCP answer and ignores the one a normal DHCP answer carries. On a network where one DHCP server does both jobs, `serverip` then stays empty and U-Boot cannot load iPXE.

With the patch U-Boot uses the DHCP server's own answer when no ProxyDHCP server has named a boot server. A ProxyDHCP answer still wins. The file U-Boot asks that server for is still `ipxe/snponly-arm64-rpi.efi` (`EFI_ARM64_RPI_FILE`).

One side effect on a network with a ProxyDHCP server: many routers put their own address into the boot server field of their DHCP answers (the one on the test network does). If the ProxyDHCP server is down, U-Boot now asks the router for the iPXE file and waits for that to time out before it resets and tries again, where it used to fail at once.

Tested on a Pi 5 on a network with a ProxyDHCP server (boots as before). The case the patch is for, a DHCP server that is also the boot server, has not been run: no such network was available for testing.

### `0005-serial-pl01x-drop-characters-received-with-an-error.patch`

Ours. Without it a Pi 5 started with `enable_uart=1` in `config.txt` never boots: U-Boot ends its autoboot countdown at the `U-Boot>` prompt and waits there. The firmware leaves one break character in the receive buffer of the debug UART (read from the register on a Pi 5: `0x500`, a zero byte with the break and framing error flags), and U-Boot's PL011 driver reported any received byte as a key press. With the patch the driver drops bytes that carry an error flag; a real key still stops autoboot. Not caused by a cable: it happens with nothing connected to the UART pins.

Applied to every model, because the driver is not specific to the Pi 5: it is also the Pi 3's console driver (with the `miniuart-bt` overlay the Pi 3's console is the PL011). The Pi 4's console is the mini UART, a different driver, so the patch changes nothing there. Seen and tested only on a Pi 5 so far; until 2026-11 the file was `rpi5/0016`.

### `0006-mmc-bcm2835-sdhost-forget-a-failed-command.patch`

Ours. Removes false warnings from the Pi 3 console. The Pi 3's SD card slot is driven by `bcm2835_sdhost`. When a command to the slot fails, for example because no card is inserted and the card does not answer, the driver returns the error but keeps the failed command as the one in progress. The next command then trips a `WARN_ON` in the driver, and every probe of an empty slot (at start-up, before iPXE, and in the local-disk scan) printed lines of `WARNING at drivers/mmc/bcm2835_sdhost.c:414/bcm2835_send_command()!`. With the patch the driver forgets a request that failed, as the Linux driver does. A working card is not affected: only the error path changes. Upstream has the same code (checked on `master`, 2026-11-19; the driver has not changed since 2024). The Pi 4 and Pi 5 card slots use a different driver. Tested on a Pi 3 without an SD card (2026-11-20): no warning lines at start-up or in the local-disk scan, only upstream's one-line `Card did not respond to voltage select! : -110` per probe; the network boot and a USB stick boot through `localboot` work as before.

### `0007-rpi-os-console-on-the-display-when-one-is-present.patch`

Ours; [rule R2](../../README.md#design-rules) (the same OS console choice on every Pi and under both firmwares). The device tree U-Boot hands to an EFI program names the serial port in `/chosen/stdout-path`, and Linux started without `console=` makes that its main console, also when a display is connected. EDK2 on the same boards removes `stdout-path` when a display is present (ConsolePrefDxe, "graphical" preference). The patch does the same in `ft_board_setup()` for every model: when U-Boot's video device is up, it removes `stdout-path` unless the environment variable `console_main` is `serial`. `build.sh` sets `console_main` from `CONSOLE_MAIN` (`build.env`, `auto` or `serial`). U-Boot's config.txt has no `hdmi_force_hotplug`, so the video device is up only when the firmware found a display.

It prints one line before the handover: `RPI: OS console on the display (stdout-path removed)` or `RPI: OS console on serial (stdout-path kept)` (`, console_main=serial` added when a display is present). Upstream has no such rule for the Pi; the closest is the Apple board code, which points `stdout-path` at the framebuffer in `ft_board_setup` when a keyboard is present. Until 2026-11-22 only the Pi 5 had a display rule (in `rpi5/0021`).

### `0008-rng-iproc_rng200-allocate-the-platform-data.patch`

Ours; an upstream bug on the Pi 4 and Pi 5 (the Pi 3 has another random number generator). The driver of their random number generator keeps its register address in a structure it fetches as platform data, but asks U-Boot to allocate it as private data. The platform data pointer is therefore null, and the driver stores the address (`0x107d208000` on a Pi 5) at memory address 0. Nothing faults, because address 0 is ordinary memory on these boards, and the driver reads the value back from there. The eight bytes it overwrites are the first instruction of the armstub: the spin table stub, or Trusted Firmware-A's BL31 when one is given with `armstub=`.

That instruction is needed again when a CPU is reset into the armstub. Trusted Firmware-A does that when Linux takes a CPU offline, also for a kexec. Seen on a Pi 5 with Trusted Firmware-A `lts-v2.14.15` as `armstub=` under U-Boot: an offlined CPU did not come back (`CPU1: failed to come online`), and a kexec'd kernel started with 1 of 4 CPUs. With the instruction written back by hand, and then with this patch, both work. The patch allocates the structure as platform data (`plat_auto` instead of `priv_auto`). Not fixed upstream when written (checked on `master` and Patchwork, 2026-11-28).

Tested on a Pi 5 (2026-11-28, Fedora CoreOS 45 live, Linux 7.2.11, Trusted Firmware-A `lts-v2.14.15` as `armstub=`): CPUs 1 to 3 offline and online again, kexec back with 4 CPUs, Ethernet and HDMI, a CPU offline and online again after the kexec; the EFI random seed is still handed to Linux (`RNG=` in the `efi:` line). Built for the Pi 3 and Pi 4, not run there. With the bootloader's built-in stub (no `armstub=`) CPUs still do not come back on a Pi 5: that stub cannot start a CPU again, which this patch does not change. That is why the build serves Trusted Firmware-A as the Pi 5's armstub ([../README.md](../README.md#trusted-firmware-a-on-the-pi-5)).

### `0009-video-bcm2835-do-not-ask-the-firmware-to-flip-the-pixel-order.patch`

Ours; an upstream bug that shows on the Pi 3 and Pi 4 as swapped red and blue on HDMI (a red netboot.xyz menu instead of a blue one), in U-Boot, in EFI programs and on the framebuffer Linux starts with. U-Boot's display driver asks the firmware for pixel order "RGB" when it sets up the framebuffer, never reads the answer, and draws in the firmware's default layout (blue in the first byte). For years the firmware ignored that request. Since firmware commit `33aead4c6e` (2024-05-03, [raspberrypi/firmware#1320](https://github.com/raspberrypi/firmware/issues/1320)) it honours it: the request flips the order relative to what `framebuffer_swap` selects, so U-Boot draws on a framebuffer with red and blue the other way round. With a `vc4-kms-v3d` overlay in `config.txt` the firmware does not act on the request, which is why adding the overlay changed the colours again.

The patch asks for order 0 (no flip). The framebuffer then has the layout U-Boot draws in with every firmware version, with or without the overlay, and `config.txt` needs no `framebuffer_swap` line. The firmware's own UEFI port (EDK2) sends no pixel order request at all and has no such line either.

Tested on a Pi 4 (2026-11-29, firmware `d131b579`), menu colour on HDMI, same `config.txt` each time and only the U-Boot binary or the named line changed:

| U-Boot | `vc4-kms-v3d-pi4` overlay | `framebuffer_swap` | Menu |
|---|---|---|---|
| with the patch | yes | not set | blue |
| with the patch | no | not set | blue |
| without the patch | no | not set | red |
| with the patch | no | `0` | red |

Built for the Pi 3 and Pi 5, not run there. The Pi 3 loses its `framebuffer_swap=0` line with this patch (the last row is why). The Pi 5's firmware has a fixed framebuffer format and does not act on the request (Raspberry Pi's engineers in raspberrypi/firmware#1904), so nothing should change there. Not fixed upstream when written (checked `main` and Patchwork, 2026-11-29). Drop it when upstream no longer requests `BCM2835_MBOX_PIXEL_ORDER_RGB`.

### `0010-bcmgenet-ignore-the-discard-count-in-the-rx-producer-index.patch`

Ours; an upstream bug in the driver of the Pi 4's Ethernet controller (GENET; also the Pi 400 and Compute Module 4). The Pi 3 and Pi 5 have other controllers and other drivers.

The controller's register `RDMA_PROD_INDEX` holds two numbers: in its low 16 bits the index of the last packet it has put into the receive ring, in its high 16 bits how many packets it had to discard because the ring was full. U-Boot's driver compared the whole register with its own 16-bit count of the packets it has taken, to tell whether a new packet is waiting. That works until the controller discards a packet for the first time. From then on the two numbers are never equal, and every call of the receive function returns a "packet": the next buffer of the ring, which holds a packet delivered long ago. Only a reset of the board ends it.

The ring fills when packets arrive faster than they are taken out, for example while an EFI program such as iPXE downloads a large file over HTTP. Seen on a Pi 4: iPXE fetched a 16 MB kernel over HTTPS and then a 3 MB file over TFTP, and that TFTP transfer stayed at a few percent for minutes. A packet capture on the server showed why: the server sent each data block once, and iPXE acknowledged block n not once but n+2 times and later thousands of times (234,229 acknowledgements for 648 data packets in five minutes), because U-Boot kept handing it old data blocks, and iPXE answers each one. The same TFTP file right after power-on took under a second. Whether the ring ever fills depends on the network: on another network the same board, files and build had fetched everything in order.

The patch masks the register to its low 16 bits where the driver reads it: in the receive function and where the ring is set up (there the unmasked value was also written back as the consumer index). Linux's driver does the same (`DMA_P_INDEX_MASK`, and it counts the discards as missed packets). Not fixed upstream when written, and no patch for it posted (checked on `master` and Patchwork, 2026-12-07).

Tested on a Pi 4 (2026-12-07): with the patch the TFTP file comes at once after the 16 MB download and again after a 100 MB download in the same iPXE session (9,455 acknowledgements for 9,437 data packets over four transfers); without it, on the same network, the transfer after the first download crawled in three of three tries.

### `0011-autoboot-do-not-erase-the-row-for-the-countdown.patch`

Ours; an upstream regression in v2026.10 that shows on every board with a display. U-Boot draws its logo in the top right corner of the screen and prints its text beside it. Since commit `af38567cad` ("autoboot: Fix inconsistent countdown output") the line `Hit any key to stop autoboot: 2` starts with the escape sequence "erase the whole line" every time it is printed. A serial terminal erases its line of text. U-Boot's video console fills the text row with the background colour across the full width of the screen, and the countdown's row lies within the height of the logo: from the first countdown line on, a black band one text row high runs through the logo.

With the patch the countdown no longer erases anything. It returns to the start of the line and prints the line again with the number in a fixed width, the number of digits of the delay it starts from, so a shorter number covers all of a longer one (the reason the erase was added). The output on a serial console is the same line without the escape sequence.

Not fixed upstream when written, and nothing posted about it (checked on `master`, `next` and Patchwork, 2026-12-07). The video console has no notion of where the logo is; upstream's `next` branch also teaches it "erase to the end of the line" (commit `32eb8bb43b`), which fills to the right edge of the screen in the same way, so a countdown that went back to that sequence would cut the logo too.

Tested on a Pi 4 with a display (2026-12-07): without the patch a band of 24 pixel rows is missing from the logo from the first countdown line until iPXE takes the screen; with it the logo is whole in every captured frame, and the serial console shows the three countdown lines without the escape sequence. Built for the Pi 3 and Pi 5, not run there.

### `0012-rpi-raise-the-arm-clock-to-the-firmware-maximum.patch`

Ours. Raspberry Pi's firmware starts the kernel it loads (here U-Boot) at its idle CPU clock, 600 MHz on a Pi 3 or Pi 4, and leaves raising it to the operating system. Linux does that when its `raspberrypi-cpufreq` driver loads. Raspberry Pi OS has the driver in its kernel; a distribution kernel has it as a module of the root file system, so the kernel start, the whole initramfs and the first part of the system run at 600 MHz. Fedora CoreOS live on a Pi 4 downloads, hashes and unpacks its 760 MB root file system in that phase: 24 s instead of 12 s, and the system answered SSH 126 s after the iPXE shell instead of 73 s. The UEFI firmware for these boards has always set the clock itself before it starts the OS ("CPU clock: Default" in its setup), which is why the same system was faster under UEFI.

With the patch U-Boot asks the firmware for the clock's maximum rate at start and sets it (`GET_MAX_CLOCK_RATE`, `SET_CLOCK_RATE` with "skip turbo", the same two calls the UEFI firmware makes) and prints one line, `ARM clock: 1500 MHz, was 600 MHz`. The "maximum" the firmware reports is the board's normal full rate (`arm_freq`), not an overclock. The operating system can still lower the clock: Linux lists the same frequencies as before (600 MHz to 1500 MHz on the Pi 4). `force_turbo=1` in `config.txt` would also start at the full rate but leaves the OS a single frequency, and `initial_turbo` ends 60 s after the firmware starts, before the slow phase is over.

Nothing like it upstream or posted when written (checked 2026-12-10: `master` has the tag's number only for other SoCs and the ARM clock id only as a definition; Patchwork searches `raspberrypi clock`, `rpi clock rate`, `rpi turbo`, `bcm283x cpu frequency`, `rpi arm_freq` find only the accepted "fallback to max clock rate for MMC clock" of 2021).

Tested on a Pi 4 Model B (2026-12-10): the full regression run passes; the line reads `1500 MHz, was 600 MHz`; Fedora CoreOS live answers SSH 73 s after the iPXE shell (126 to 135 s without the patch, 68 s under UEFI); Debian and Raspberry Pi OS over NFS are unchanged (22 s and 28 s); power-on to the menu is unchanged (35 s); the board draws 3.1 to 3.3 W waiting at the menu with and without the patch. Pi 5: Fedora CoreOS boots and starts in the same time as before (41 s; it was not slower under U-Boot than under UEFI to begin with), checked over SSH without a serial console, so the line it prints was not read. Pi 3: reaches the boot menu; no serial console was connected and no system was booted.

### `0013-rpi-pass-the-bootloader-node-through-to-the-os-devicetree.patch`

Not ours: upstream commit `dad867ba2715` (Gregor Herburger, "rpi: pass the bootloader node through to the OS devicetree", in `next` and v2027.01-rc4), taken unchanged with only its context adjusted to v2026.10. It adds `copy_node_all_properties()` and copies the firmware tree's `/chosen/bootloader` node with all its properties into a tree U-Boot loads (`update_fdt_from_fw()`). The Pi 4 and Pi 5 bootloader puts its version, build time, boot mode, boot partition, `tryboot` state and reset reason there; Raspberry Pi's tools read it (`rpi-eeprom-update` takes the running bootloader's version from `build-timestamp`, A/B boot tools take `partition`), and Raspberry Pi's kernel allows suspend only when the node says so. Without it these were missing with `UBOOT_EFI_FDT=upstream` and for a tree loaded from a disk. A firmware tree without the node leaves the loaded tree alone. Patches `0014` and `0015` use the same helper. Run on a Raspberry Pi 4 (2026-12-21) together with those two, see patch `0015`: Raspberry Pi OS on the upstream tree has `/chosen/bootloader` (boot mode, version, `tryboot`, ...). Drop at the bump to v2027.01.

### `0014-rpi-carry-the-psci-start-method-over-to-a-loaded-tree.patch`

Ours (until 2026-12-21 this file was `0013`). Without it a Pi 4 with Trusted Firmware-A as its armstub (`UBOOT_RPI4_ARMSTUB=tfa`, the default) runs Linux on one CPU of four whenever the tree U-Boot hands over is not the firmware's own: with `UBOOT_EFI_FDT=upstream`, and for a tree loaded from a disk by a boot script (`booti`, extlinux). Measured on a Pi 4 with `UBOOT_EFI_FDT=upstream` before the patch: every system had 1 CPU, `no /psci node`, kexec refused to load, boots took 20 to 50 s longer.

What decides it: the Linux trees of the Pi 3 and Pi 4 (`bcm2837.dtsi`, `bcm2711.dtsi`) start the secondary CPUs by `spin-table`, with `cpu-release-addr` 0xd8 to 0xf0, where the Pi firmware's built-in armstub keeps them waiting. BL31 as the armstub keeps them in its own holding pen instead (a mailbox at 0x100) and starts them only by PSCI `CPU_ON`; nothing reads the release addresses. BL31 announces this in the tree the Pi firmware loaded (`rpi4_prepare_dtb()` in `plat/rpi/rpi4/rpi4_setup.c`): it adds `/psci`, sets `enable-method = "psci"` in every CPU node (it leaves `cpu-release-addr`, which the Linux binding uses only with `spin-table`), reserves its own memory (`atf@0`, 0 to 0x80000, `no-map`, written by `fdt_add_reserved_memory()` with only `reg` and `no-map`) and removes the spin table's 4 KiB `/memreserve/` at 0. That tree is U-Boot's own, and U-Boot hands it over by default. A tree U-Boot loads itself never passed through BL31, and `update_fdt_from_fw()`, which copies other firmware settings into such a tree (model, CMA size, DMA ranges, MAC PHY address, ...), did not copy these. The missing reservation is the second fault: U-Boot's EFI memory map marks only the first page as reserved (`RPI_EFI_NR_SPIN_PAGES`), and the firmware tree's `atf@0` reaches it only as boot-services data, which Linux reuses; with a tree that lacks the node, nothing kept Linux out of BL31.

The patch adds `copy_psci_from_fw()` to `update_fdt_from_fw()`, so it runs wherever U-Boot fixes up a tree that is not its own (`ft_board_setup()`). It acts when the firmware's tree has `/psci` and a CPU that the firmware's tree starts by PSCI either has another `enable-method` in the loaded tree or still has a `cpu-release-addr` there (a spin-table tree in which a loader already switched the method, see below). Then, each step only where the loaded tree lacks it:

- `/psci` with the firmware tree's properties, first, so that no CPU is switched without it; a `phandle` the loaded tree's `/psci` already has is kept, and none is taken from the firmware's tree. If the copy fails it prints `RPI: cannot copy /psci` and changes nothing else;
- `enable-method = "psci"` in those CPU nodes. `cpu-release-addr` is left in place, as BL31 leaves it;
- the firmware tree's reserved-memory nodes that are `no-map`, enabled and have no `compatible`: the nodes EL3 firmware adds (BL31's `atf@0`; with a multi-stage TF-A build also its mailbox and secure memory). The Pi firmware's own nodes all carry a `compatible` (`linux,cma`, and `nvram@0` and `nvram@1`, the bootloader's configuration and public key, which the firmware can enable with real addresses), so none of them is copied. A node is added by `fdtdec_add_reserved_memory()` under the firmware's name, re-encoded for the loaded tree's cell sizes, and skipped when the loaded tree has a node of that name or the same region;
- removal of the loaded tree's 4 KiB `/memreserve/` at 0 when the firmware's tree has none at 0, as BL31 does.

So a second pass over the same tree changes nothing. It prints `RPI: secondary CPUs started by PSCI, as in the firmware's tree` only when it changed something. By path, on a Pi 4 with BL31:

- `bootefi` with a tree address (`UBOOT_EFI_FDT=upstream`: the upstream tree U-Boot hands to iPXE) and `booti`/`bootm` with a tree from a disk: the full change, one message per tree;
- `bootefi` without a tree address (`UBOOT_EFI_FDT=firmware`): U-Boot fixes up a copy of the firmware's own tree, which already says all of it; no change, no message;
- a tree passed through the EFI Device Tree Fixup Protocol: iPXE's `fdt` (ipxe-build patches `0001` and `0002`) arrives with `/psci` and `enable-method = "psci"` already copied by iPXE, but with `cpu-release-addr`, the `/memreserve/` at 0 and no `atf@0`; U-Boot adds `atf@0` and removes the `/memreserve/` (one message per fixup call). A loader that copies nothing itself (systemd-boot) gets the full change.

The helper that copies a node, `copy_node_all_properties()`, comes from patch `0013` (upstream's `dad867ba2715`); until 2026-12-21 this patch carried its own copy of it.

Per family: on the Pi 4 with BL31 it is what makes the upstream tree usable. On the Pi 3 under U-Boot (no BL31: the firmware's spin-table stub) and on a Pi 4 with `UBOOT_RPI4_ARMSTUB=firmware`, the firmware's tree has no `/psci` and nothing changes: there the upstream tree's `spin-table` is right. On the Pi 5 the upstream tree has `/psci`, `enable-method = "psci"`, no `cpu-release-addr` and `atf@0` in its source (`bcm2712.dtsi`), so nothing changes either.

Checked off the board (2026-12-20), by compiling the patched functions on a PC against U-Boot's libfdt and running them on the built trees, each result then run through a second pass: Raspberry Pi's `bcm2711-rpi-4-b.dtb`, changed as BL31 changes it, against upstream's `bcm2711-rpi-4-b.dtb` and `bcm2711-rpi-400.dtb` and against Raspberry Pi's unchanged tree gives `/psci` (BL31's properties), four CPUs with `psci`, `atf@0` (0 to 0x80000, `no-map`) and no `/memreserve/`; the upstream Pi 4 tree as iPXE's patch `0001` leaves it gains `atf@0` and loses the `/memreserve/`, and nothing else (a `phandle` on its `/psci` is kept); with `nvram@0` and `nvram@1` enabled at real addresses in the firmware's tree, no `nvram` node is copied; the firmware's tree into a copy of itself, Raspberry Pi's Pi 3 and Pi 4 trees without BL31's changes against the upstream ones, and every `bcm2712` tree (upstream and Raspberry Pi's) leave the loaded tree byte for byte as it was, with no message; every second pass changes nothing and prints nothing. Builds for the Pi 3, Pi 4 and Pi 5 compile without warnings. Run on a Raspberry Pi 4 (2026-12-21, without patches 0013 and 0015): with `UBOOT_EFI_FDT=upstream`, Fedora CoreOS (also after kexec), Debian and Raspberry Pi OS came up with 4 CPUs and took CPUs 1-3 off and on again, with `/psci` and `atf@0` (no-map) in the running tree, where there was 1 CPU before; with `UBOOT_EFI_FDT=firmware` the regression run passed unchanged. The same day again with patches `0013` and `0015`: 4 CPUs in every system. Not yet run on a Raspberry Pi 3 or 5.

### `0015-rpi-pass-the-system-node-through-to-the-os-devicetree.patch`

Ours. Raspberry Pi OS (Raspberry Pi's kernel) on a tree U-Boot loads itself (`UBOOT_EFI_FDT=upstream`, a tree from a disk) came up `degraded`: `rpi-eeprom-update.service` failed with `arithmetic expression: expecting ')': "(0x >> 23) & 1"`, because it found no board revision code.

What decides it: the Pi firmware adds a `/system` node to the tree it loads, with `linux,revision` (the board's revision code, for example `0xc03111`) and `linux,serial` (its serial number). No Linux source tree has the node, Raspberry Pi's or upstream's; the firmware writes it at every start. Raspberry Pi's kernel prints the `Revision` line of `/proc/cpuinfo` only from `/system/linux,revision` (`arch/arm64/kernel/cpuinfo.c`; mainline has no such line on arm64), and Raspberry Pi's tools identify the board by that property or that line: `rpi-eeprom-update`, `rpi-otp-private-key`, `rpi-manufacture-info`, `raspi-gpio`, and libraries that drive the board's hardware directly. Raspberry Pi's `vc_mem` driver reads it too. `update_fdt_from_fw()` did not copy it. (`Serial` and `Model` in `/proc/cpuinfo` come from the root's `serial-number` and `model`, which U-Boot already sets: `serial-number` from its `serial#`, `model` copied from the firmware's tree.)

The patch copies `/system` with all its properties from the firmware's tree with `copy_node_all_properties()` (patch `0013`), as the bootloader node is copied. A firmware tree without `/system` adds nothing (no empty node); a loaded tree that already has the same node, such as the copy of the firmware's tree U-Boot hands over with `UBOOT_EFI_FDT=firmware`, stays byte for byte as it was. It runs on every Pi and on every path through `ft_board_setup()`: `bootefi` with a tree address, the EFI Device Tree Fixup Protocol and `booti`/`bootm`. No message.

The firmware also puts other facts into `/chosen` that `update_fdt_from_fw()` does not copy, even with these patches: `rpi-boardrev-ext`, `rpi-min-boot-ver`, `rpi-serial64`, `rpi-machine-id`, `rpi-sdram-size-gbit`, `os_prefix`, `overlay_prefix` and the `power` node (Pi 5 PMIC reset reason). `rpi-eeprom-update` uses `rpi-min-boot-ver` only for a warning about an old package; the others serve Raspberry Pi's keyboard updater, its A/B and provisioning tools and `dtoverlay`. A distribution's userland reads none of them.

Upstream: Fiona Klute posted the same copy twice ("rpi: copy /system/linux,{serial,revision} from firmware FDT", 2025); the Raspberry Pi maintainer asked for changes (no binding for `/system`; better to pass the firmware's tree to Raspberry Pi's kernel), and no new version followed. A 2026-09 posting with the same aim was not in a reviewable form. Upstream later copied the whole bootloader node instead of single properties (patch `0013`), which this patch follows.

Checked off the board (2026-12-21), with `update_fdt_from_fw()` compiled on a PC against U-Boot's libfdt and run on Raspberry Pi's trees with the firmware's additions written in (`/system`, `serial-number`, the `/chosen` properties and nodes above): the upstream Pi 4, Pi 400, Pi 3 B, Pi 3 B+, Pi 5 and Pi 5 D0 trees and Raspberry Pi's Pi 4 tree as from a disk gain `/system` with both properties, and `/chosen/bootloader` where the firmware's tree has it; a firmware tree without `/system` adds none; each firmware tree into a copy of itself, and every result run through a second pass, stay byte for byte as they were. Run on a Raspberry Pi 4 (2026-12-21, with patches `0013` and `0014`): with `UBOOT_EFI_FDT=upstream`, Raspberry Pi OS came up `running` with no failed unit in four boots (a shared, an own and a layered NFS root, and an iSCSI disk), where it was `degraded` before; `/proc/cpuinfo` has the `Revision` line (`d03115`), `/system/linux,revision` holds the same value, `rpi-eeprom-update.service` ends without an error and `rpi-eeprom-update` prints the bootloader's dates. With `UBOOT_EFI_FDT=firmware` a full regression run (Fedora CoreOS, Debian, Raspberry Pi OS) passed without a failure. Not yet run on a Raspberry Pi 3 or 5.

### `rpi5/0001` to `rpi5/0014`: Raspberry Pi 5 support (the RP1 chip)

Upstream U-Boot has no driver for the RP1 chip, which carries the Pi 5's Ethernet and USB, so a stock build starts on a Pi 5 and then has no network. These patches add the missing pieces: the RP1 device with its clock, GPIO and pin drivers, Ethernet (macb) on the RP1, the board code that starts the RP1, and the defconfig changes.

They are not ours. They come from [siderolabs/sbc-raspberrypi pull request 88](https://github.com/siderolabs/sbc-raspberrypi/pull/88) (open and unmerged when taken, branch head `9abca1be155611111be455ce4c10bc98ebf49108`, written for U-Boot v2026.01). Each file keeps its original header and number. The published files did not apply as they were, so they were first re-exported against U-Boot v2026.04 and then rebased onto v2026.10.

U-Boot v2026.10 has its own BCM2712 PCIe driver, reset drivers and memory map, so the set is smaller than the original 14:

| Patch | State for v2026.10 |
| --- | --- |
| `0001` BCM2712 SoC support | cut down to the `BCM2712` Kconfig option and the board type header; upstream's memory map is used |
| `0002` built-in device trees | dropped; U-Boot uses the device tree the firmware passes, and upstream's device tree files changed |
| `0003` PCIe controller | cut down to the RP1's PCI IDs; upstream's driver is used |
| `0005` reset drivers | dropped; upstream has the same drivers |
| `0011` NVMe address translation | dropped; upstream's own fix in v2026.10 does not cover the Pi 5, see `rpi5/0023` |
| `0004`, `0006` to `0010`, `0012` to `0014` | rebased, content unchanged apart from merge fixes (`0014` no longer sets the reset drivers, which the upstream defconfig already enables) |

Drop the set when upstream U-Boot supports the Pi 5's Ethernet.

On a U-Boot version bump: first go through the U-Boot rows of [UPSTREAM-TRACKING.md](../../UPSTREAM-TRACKING.md) and drop each patch whose "Drop when" is met (for the Pi 5 set: Torsten Duwe's RP1 series upstream). Then clone U-Boot with both tags, commit the patches one by one on the old tag, cherry-pick them onto the new tag and resolve what conflicts, then export each commit with `git diff` below the old header. Boot a Pi 5 on the result before pushing; `build.sh` only proves that the patches apply.

### `rpi5/0015-net-macb-init-the-phy-only-once.patch`

Ours, and required for a reliable boot. With the patches above, every start of the Ethernet interface pulses the PHY's reset line and reconfigures the PHY, so the link drops and renegotiates each time. U-Boot's own `dhcp` and `tftpboot` cope with that. iPXE, which starts DHCP immediately after U-Boot hands the interface over, does not: on a Pi 5 about half of the boots lost the ProxyDHCP answer, iPXE then did not know the boot server and rebooted. The patch resets and configures the PHY only on the first start.

Measured on a Pi 5: 2 of about 8 boots reached `boot.ipxe` without it, 5 of 5 with it, and the time from U-Boot to `boot.ipxe` dropped from about 45 s to about 19 s.

### `rpi5/0017-rpi-console-on-the-gpio-header.patch`

Ours. Gives the Pi 5 a console on GPIO 14 and 15, the pins where the Pi 3 and Pi 4 have theirs, so the same serial cable works on all three. Without it U-Boot on a Pi 5 talks only to the debug UART on the 3-pin connector between the HDMI ports, and those GPIO pins are not connected to any UART while U-Boot runs.

The console is added only when the firmware's device tree names the RP1's UART0 `serial0` and enables it, which is what `enable_uart=1` in `config.txt` does; with `enable_uart=0` nothing changes. It is a second console next to the debug UART and HDMI, for output and input, so U-Boot, iPXE and the netboot.xyz menu can be read and driven over the cable. The RX pin gets its pull-up so that an unconnected pin is not read as key presses. The device tree handed to what boots next is not changed.

Limits: U-Boot's first lines (banner, memory, `MMC:`) are printed before the RP1 chip is up, so they cannot be printed on the cable when they happen; `rpi5/0019` replays most of them. The firmware's own messages never appear on GPIO. The patch relies on the RP1's UART clock running from the 50 MHz crystal, which is how the board starts; if it finds anything else it prints a message and adds no console. It needs `0005` so that line noise is not taken for a key.

### `rpi5/0018-net-macb-start-autonegotiation-at-probe.patch`

Ours. Makes the Pi 5 boot about 4 seconds faster. Before it, the Ethernet PHY was reset and configured at the first start of the interface, which is U-Boot's `dhcp`, and that start then waited about 3.5 seconds for the link to be negotiated. The patch resets and configures the PHY when U-Boot finds the network device (the `Net:` line) and starts the negotiation there without waiting. The link comes up during the USB scan and the boot delay, and `dhcp` finds it up.

A start that comes before the negotiation has finished prints `Waiting for autonegotiation...` and waits for it instead of restarting it. If the early setup fails, the first start does the setup again as before. It builds on `rpi5/0015` (the PHY is still set up only once).

Measured on a Pi 5, from the `Net:` line to the iPXE banner: 9.3 s without the patch, 5.1 s with it (two resets and two boots from power-off). The first DHCP answer also arrives sooner (about 0.1 s instead of 0.8 s), because the first requests are no longer sent into a link that has just come up. Not tested: a boot with the Ethernet cable unplugged.

### `rpi5/0019-rpi-replay-earlier-output-on-the-gpio-console.patch`

Ours. Shows on the GPIO console what U-Boot printed before that console existed. It turns on U-Boot's console recorder for the Pi 5 build (`CONFIG_CONSOLE_RECORD`, 8 KiB, from relocation on) and, when `rpi5/0017` starts the GPIO console, prints the recorded text there between two marker lines:

```
--- U-Boot 2026.10-pxe-<commit> (<build date>): earlier output, replayed ---
RPI 5 Model B (0xd04170)
Core:  81 devices, 20 uclasses, devicetree: board
MMC:   mmc@fff000: 0, mmc@1100000: 1
...
RPI: RP1 initialized successfully
--- end of replay, live from here ---
Net:   eth0: ethernet@100000
```

The markers are there because the replayed lines are not printed when they happen: in a timed capture they all carry the time of the replay. The replay goes to the GPIO console only; the debug UART and HDMI saw the lines live. Recording stops after the replay. The banner and the `DRAM:` line are printed before relocation and are not recorded, which is why the first marker gives the version. The replay takes under 0.1 s.

The patch also selects the UART function before it enables the TX pad and leaves the line idle for 2 ms before the first character.

One or two junk bytes (`0xd5 0x00` after a reset, zero bytes after a power cut) show up in a capture just before the first marker. They are not sent by U-Boot's console: a capture with a time for every read shows them in the same millisecond as the `resetting ...` line, 22 seconds before the console starts. The reset lets go of the TX pin, the line drops, and the serial adapter reports that as a character. Nothing in U-Boot can prevent it; a `gpio=14=pu` line in `config.txt` did not either (tried).

Tested on a Pi 5: a reset and a boot from power-off show the replay and reach `boot.ipxe`; with `enable_uart=0` (no GPIO console, nothing replayed) the board boots as before.

### `rpi5/0020-rpi-let-efi-payloads-use-ram-below-4gb-on-the-pi-5.patch`

Ours. Programs U-Boot starts with `bootefi` (iPXE, and the Linux kernel iPXE starts) take their memory from U-Boot's memory manager (LMB). Upstream reserves all RAM above `ram_top` there, which on a Raspberry Pi is the end of the first DRAM bank, about 1 GB, because some BCM2711 devices cannot DMA further. On a Pi 5 with 8 GB that left about 990 MB: Flatcar's 363 MB initrd failed with `EFI stub: ERROR: Failed to load initrd: 0x8000000000000009` (out of resources), because iPXE holds the initrd and the EFI stub needs a copy. Upstream's BCM2712 MMU map also covered only the first 1 GB.

The patch, for the BCM2712 only:
- maps DRAM up to the top of the RAM the firmware reports below 4 GB (from its `/memory` nodes; never less than upstream's first 1 GB, which also holds the framebuffer above the first bank);
- turns on `LMB_ARCH_MEM_MAP` with `BCM2712` in `lib/Kconfig` (the option has no prompt, so a defconfig line is ignored) and adds a board `lmb_arch_add_memory()` that adds the DRAM banks and reserves only RAM above 4 GB.

Every DMA master of the BCM2712 reaches that range: the AXI bus and the PCIe inbound window to RP1 (USB, Ethernet) cover 64 GB from address 0 (`dma-ranges` in the firmware's device tree), and the SD controller uses 32-bit SDMA. Other SoCs keep the `ram_top` limit.

By RAM size: 1 GB boards keep what they had; 2 GB and 4 GB boards give all their RAM; 8 GB and 16 GB boards give the first 4 GB and keep the rest reserved as before. Only the 8 GB board was tested; the other sizes follow from the banks the firmware reports (checked by calculation).

Tested on the 8 GB Pi 5: `bdinfo` shows only `0x100000000-0x1ffffffff` reserved (before: everything from `0x40000000`); writing and reading `0xfff00000` from the U-Boot prompt works; Flatcar's initrd loads (`EFI stub: Loaded initrd`) with both device trees; iPXE, the netboot.xyz menu and Debian 13's installer work as before.

### `rpi5/0021-rpi-gpio-uart-as-the-os-console.patch`

Ours. Puts the OS console on GPIO 14 and 15, as on the Pi 3 and Pi 4, for both trees a Pi 5 can hand over.

**Raspberry Pi's own tree** (the default, `UBOOT_EFI_FDT=firmware`): it names the debug connector's UART in `stdout-path` (`serial10:115200n8`), while Raspberry Pi's Pi 3 and Pi 4 trees name `serial0`, the GPIO UART, which is `serial0` on the Pi 5 too. When the firmware's UART0 is enabled (`enable_uart=1`), `stdout-path` becomes `serial0:115200n8` and U-Boot prints `RPI: device tree: OS console on the GPIO UART (serial0)`. Raspberry Pi OS gets the same with `console=serial0,115200` on its command line; a tree handed over through EFI must say it itself. Without the patch Alpine's `linux-rpi` had its console on `ttyAMA10` (2026-11-23).

**An upstream device tree**: gives Linux a console on GPIO 14 and 15 when U-Boot hands over an upstream device tree (`UBOOT_EFI_FDT=upstream`). Those trees, built from `dts/` at the repository root, carry the RP1's UART0 as an `arm,sbsa-uart` node (enabled in the tree since 2026-11-23, so the `okay` below changes nothing any more) with the aliases `serial0` and `uart0` and `stdout-path = "serial0:115200n8"` (see [dts/README.md](../../dts/README.md)). When the firmware loads such a tree itself, as it does under UEFI, it applies `config.txt` to it. A tree U-Boot fetches over TFTP never passes through the firmware, so the patch does the same in `ft_board_setup()`, which runs on every tree `bootefi` hands over:

when the firmware's own tree has its UART0 enabled (`enable_uart=1`, the same test as `rpi5/0017`), the node gets `status = "okay"` and the alias `console`, as the firmware's `uart0_console` parameter does. Whether `stdout-path` stays is decided for every model by `0007`.

It prints one line, for example `RPI: device tree: GPIO UART enabled`. Other trees are left alone. The firmware test moves into a function shared with `rpi5/0017`.

### `rpi5/0022-rpi-run-the-fan-of-the-pi-5.patch`

Ours. Makes U-Boot drive the fan of a Pi 5 or CM5. The fan connector takes its speed signal from RP1 GPIO 45, active low. The Raspberry Pi bootloader drives that pin high after it has probed the fan (its release notes of 2024-12-19 and 2025-01-06: the fan at full speed during boot was found distracting), so the fan stands still until an operating system with a fan driver runs: for as long as the board waits in U-Boot, in iPXE or at a boot menu, and for good under a kernel whose device tree describes no fan (upstream Linux 7.3). A `gpio=45=op,dl` line in `config.txt` does not change that: the bootloader sets the pin after reading it.

`RPI5_FAN` (`build.env`) selects what U-Boot does when it has found the RP1:

- `ramp` (default, Kconfig `RPI5_FAN` and `RPI5_FAN_RAMP`): channel 3 of the RP1's PWM1 block drives the pin, set up as Raspberry Pi's kernel does (50 MHz clock, 24 kHz, inverted), and a cyclic function sets the duty from the SoC's temperature sensor (the BCM2712's AVS monitor) every two seconds: off below `RPI5_FAN_START_TEMP`, 30 % there, rising in a straight line to full speed at `RPI5_FAN_MAX_TEMP`, off again 5 degrees below the start. Without a valid reading the fan runs at full speed. The cyclic function runs while U-Boot waits and while an EFI program calls boot services.
- `on` (`RPI5_FAN` without `RPI5_FAN_RAMP`): the pin is an output driven low, full speed from then on.
- `firmware` (neither option): the pin is left as the bootloader set it.

When an operating system is started (`board_quiesce_devices()`: `bootm` and ExitBootServices) nothing adjusts the fan any more, so in `ramp` mode it is left at `RPI5_FAN_OS_PERCENT` (Kconfig of the same name; build.sh sets all four from [build.env](../../build.env), and CI checks that the patch's Kconfig defaults equal build.env): the PWM keeps that duty, or, for 100, the pin is driven low, which needs no clock. A test build that left 40 % was booted into Fedora CoreOS 45 (Linux 7.3.4) and Debian 13 (7.3.4 from backports): minutes later the pin still had its PWM function and read low in 22 of 60 samples, and the PWM clock was still enabled, so a kernel without a driver for the PWM leaves it running. A fan driver takes the fan over, as Raspberry Pi's kernel does; a system without one keeps a fan at that speed instead of none. The Pi 500 has no fan connector and is left alone.

It prints one line: `RPI: fan follows the SoC temperature (off below 50 C, full speed at 75 C; now 41 C)` or `RPI: fan at full speed (RP1 GPIO 45 low)`.

Tested on a Pi 5 B with the active cooler, no serial or HDMI cable (2026-12-10, `ramp` with the defaults): waiting in U-Boot, with temperature, tachometer and duty read from the registers every 15 s, the fan stayed off up to 50 °C, started at 30 % (1400 rpm) and settled at 52 to 55 °C with 36 to 42 % (2400 to 2900 rpm) at 5.1 to 5.6 W; after ten minutes waiting in iPXE, Raspberry Pi OS found 55.7 °C at 15 s uptime (66.7 °C without the patch) and its fan driver took over (1700 rpm); Fedora CoreOS 45, which has no fan driver, boots as before and finds GPIO 45 an output that reads low. With the pin simply driven low (what `on` does) the same ten minutes ended at 41.9 °C with 6.2 to 6.5 W. Builds with `on` and with `firmware` were booted into Fedora CoreOS: the pin reads low with `on` and high (fan still, 4.6 to 4.8 W) with `firmware`. Not tested: a CM5, a Pi 500.

## Tried and not kept

- Lowering U-Boot's `Not a PE-COFF file` message to debug level. iPXE offers every file it downloads to the firmware as a possible EFI program first, scripts included, so the line is printed after every script. It is noise there, but it is also the only hint when the iPXE binary itself arrives corrupt, so it stays as upstream prints it.

## Not a patch

`build.sh` switches the Pi 5 build from the lwIP network stack back to the classic one (`NET_LEGACY`). Since v2026.10 `rpi_arm64_defconfig` selects lwIP, which cannot take the boot server from the ProxyDHCP answer; U-Boot then asks the router for the iPXE file. The build fails if `SERVERIP_FROM_PROXYDHCP` is missing from the final configuration.

The boot environment (`bootp_vci`, `netboot` and `bootcmd`) is generated by `build.sh`, because it contains the iPXE file name and per-model parts.

`build.sh` also builds the upstream Linux device trees of every family from devicetree-rebasing at `RPI_DT_TAG` (`build.env`; Pi 5: with the RP1's UART0 added; `dts/build-rpi-upstream.sh` at the repository root, shared with rpi-uefi-build) and serves them as `rpi/upstream/broadcom/`, for boot scripts that load one by the `FdtFile` variable. With `UBOOT_EFI_FDT=upstream` (not the default; every Pi) `netboot` fetches `rpi/upstream/${fdtfile}` before iPXE and hands it to `bootefi`, so the kernel iPXE starts gets it; a board without an upstream tree (CM3, CM4, CM5, Pi 500) gets the firmware's tree. The firmware's tree describes RP1 as Raspberry Pi's kernel expects (`simple-bus` under PCIe); upstream Linux expects a PCI device node (`pci1de4,1`), so a distribution kernel finds no Ethernet or USB behind RP1 with the firmware's tree.

### `rpi5/0023-dm-core-find-the-dma-range-of-an-ancestor.patch`

Upstream commit `3f37989add09` (Torsten Duwe, in v2027.01-rc4), unchanged. Lets U-Boot read an NVMe drive on a Pi 5. On the Pi 5's external PCIe port the system RAM sits at PCIe address `0x10_0000_0000`, and every address given to the drive needs that offset. U-Boot reads it from the `dma-ranges` of the device's parent in the device tree; the parent of an NVMe drive is the PCIe bridge, which U-Boot finds by scanning the bus and which has no device tree node, so the offset was taken as 0 and the drive's first command timed out (`Failed to probe 'nvme#0': err=-110`, as described in the release notes of [siderolabs/sbc-raspberrypi v0.3.1](https://github.com/siderolabs/sbc-raspberrypi/releases/tag/v0.3.1), which carries the same commit on v2026.10). The patch walks up to the nearest ancestor that has a node.

Not tested here with a drive: none was available. Drop it at the update to v2027.01.
