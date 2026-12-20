# Shared device tree sources

Used by both Raspberry Pi firmware builds, `rpi-uboot-build` and `rpi-uefi-build`, so a Pi 5 gets the same device tree under U-Boot and under UEFI. Both Dockerfiles copy this directory to `/dts` from the named build context `dts` (`docker build --build-context dts=dts ...` in CI, `additional_contexts` in the compose files). A change here rebuilds both images.

## Source: devicetree-rebasing

The trees are built from [devicetree-rebasing](https://git.kernel.org/pub/scm/linux/kernel/git/devicetree/devicetree-rebasing.git), the device tree files of the Linux tree with one tag per Linux release (the same layout as U-Boot's `dts/upstream`, which is a copy of it). The release is pinned in [build.env](../build.env) by `RPI_DT_TAG` (before 2026-11-25 the trees came from U-Boot's own copy, Linux 7.1) and `RPI_DT_COMMIT`, the commit the tag must point to. `fetch-rpi-dts.sh <tag> <commit> <dir>` fetches only `include/`, `src/arm64/broadcom/` and `src/arm/broadcom/` and fails on a commit mismatch; both Dockerfiles run it (`/rpi-dts`), so U-Boot and UEFI serve the same trees, and the pin is independent of the U-Boot version.

**Bumping `RPI_DT_TAG`:** set the tag and its commit in `build.env` (`git ls-remote <url> 'refs/tags/<tag>^{}'`), build both firmware images, and boot a Pi 5 under both firmwares with an OS that uses the upstream tree (Fedora CoreOS): Ethernet, USB, HDMI (and how long the display waits), temperature and fan, the console on the GPIO pins. From `v7.4-dts` on, `rpi5-thermal-pwm.dtsi` is no longer included (see below) and can be deleted. For v7.4 also a D0 board (its root compatible loses `brcm,bcm2712`) and Pi 3/4 (DMA ranges).

## What is built

`build-rpi-upstream.sh <src> <out> <dtc> <gcc> <family>` builds the upstream Linux device trees of one Pi family from devicetree-rebasing at `RPI_DT_TAG` (see above), with symbols (`dtc -@`), as `broadcom/<board>.dtb`:

| Family | Boards | Added |
| --- | --- | --- |
| `rpi3` | `bcm2837-rpi-3-b`, `bcm2837-rpi-3-b-plus`, `bcm2837-rpi-3-a-plus`, `bcm2837-rpi-zero-2-w` | nothing: the console UART is in upstream's tree |
| `rpi4` | `bcm2711-rpi-4-b`, `bcm2711-rpi-400` | nothing: the console UART is in upstream's tree |
| `rpi5` | `bcm2712-rpi-5-b`, `bcm2712-d-rpi-5-b` | `rp1-uart0.dtsi`, `rpi5-wifi-mac.dtsi`, `rpi5-fan.dtsi`; before Linux 7.4 also `rpi5-thermal-pwm.dtsi` |

rpi-uboot-build builds every family and serves them as `rpi/upstream/broadcom/<board>.dtb`; boot scripts load the one an OS needs through the firmware's `FdtFile` variable (`fdt tftp://${next-server}/rpi/upstream/${efi/FdtFile:string}`, [rule R3](../README.md#design-rules)). With `UBOOT_EFI_FDT=upstream` U-Boot hands the board's tree to iPXE itself, and with `UEFI_DT=upstream` rpi-uefi-build builds the trees of each family as its board trees, under the names the Pi firmware asks for. The Compute Modules are left out: U-Boot's `fdtfile` names (`bcm2837-rpi-cm3.dtb`, `bcm2711-rpi-cm4.dtb`) are not upstream's (`-cm3-io3`, `-cm4-io`), so a CM keeps the firmware's tree.

Upstream trees are needed because Raspberry Pi's own trees describe the RP1 chip the way Raspberry Pi's kernel expects; a distribution kernel (Fedora CoreOS, Debian) finds no Ethernet or USB with them.

## `rp1-uart0.dtsi`: the GPIO console

The upstream trees have no node for the RP1's UART0, the UART on GPIO 14 and 15 that the Pi 3 and Pi 4 use as their console. Without it Linux has no console on those pins under either firmware, and UEFI cannot find its own GPIO console either. The file adds:

- `uart0: serial@40030000` under the RP1, `arm,sbsa-uart`, enabled (since 2026-11-23; upstream's Pi 3 and Pi 4 trees ship their console UART enabled too, and a tree a loader installs with `fdt` gets no firmware fixups under UEFI). A PL011 node (`arm,pl011` with `arm,primecell`) does not work: the AMBA bus claims the registers when it creates the device, the RP1 driver already holds them, and the probe fails with `EBUSY`. The SBSA driver needs no clock and keeps the 115200 baud the firmware set.
- aliases `serial0` and `uart0` pointing to it.
- `stdout-path = "serial0:115200n8"`, so Linux puts its console there without `console=`.
- `__overrides__` `uart0` and `uart0_console`, copied from Raspberry Pi's `bcm2712-rpi.dtsi`: the Pi firmware applies `enable_uart=1` through them.

Who enables the node and decides the console:

| Who loads the tree | `enable_uart=1` (in every config.txt both firmware builds write) | Display present |
| --- | --- | --- |
| UEFI: the Pi firmware, as the board tree (only with `UEFI_DT=upstream`) | the firmware applies `uart0_console` (node already enabled) and adds alias `console` | EDK2 (ConsolePrefDxe) removes `stdout-path` unless `CONSOLE_MAIN=serial`: Linux uses the display |
| U-Boot, from `rpi/upstream/` over TFTP (only with `UBOOT_EFI_FDT=upstream`); the Pi firmware never sees it | patch `rpi5/0021` adds alias `console` | patch `0007` (all Pis) removes `stdout-path` unless `CONSOLE_MAIN=serial` |
| iPXE `fdt` from `rpi/upstream/` by the `FdtFile` variable, under either firmware | node enabled in the tree; under U-Boot also `0021` through the EFI Device Tree Fixup Protocol | iPXE drops `stdout-path` when the firmware's tree has none ([ipxe-build](../ipxe-build/patches/) patch `0001`); under U-Boot also `0007` |

Without a display, Linux's console is the GPIO UART: kernel messages from the start and a login prompt on the serial cable.

## `rpi5-wifi-mac.dtsi`: the Wi-Fi MAC

A Pi 5's Wi-Fi MAC is in the SoC's OTP. The Pi firmware writes it into `local-mac-address` of the node alias `wifi0` names, as it does for Ethernet through `ethernet0`. Raspberry Pi's tree has both; upstream's has neither, so brcmfmac took the `macaddr` line of the nvram file and every Pi 5 had the Wi-Fi MAC `b8:27:eb:74:f2:6c`. The file adds alias `wifi0` and an all-zero `local-mac-address` on the Wi-Fi node:

- when the Pi firmware loads the tree itself (UEFI with `UEFI_DT=upstream`), it fills in the address;
- when iPXE loads the tree with `fdt`, it copies the address from the firmware's tree ([ipxe-build](../ipxe-build/patches/) patch `0001`);
- a loader that fills nothing leaves zeros, which brcmfmac ignores: the same as without the property.

With the alias, systemd names the Wi-Fi interface after it, `wld0` instead of `wlan0`, as `ethernet0` gives `end0`; a configuration that names `wlan0` must be changed (or match the interface by MAC address).

The Pi 3B+ and Pi 4 need nothing: their Wi-Fi modules carry their own MAC, which brcmfmac prefers over the nvram file.

## `rpi5-fan.dtsi`: the fan by temperature

The Pi 5's fan connector takes its speed signal from RP1 GPIO 45, the output of channel 3 of the RP1's PWM1 block, active low. Upstream's tree (Linux 7.4) has the SoC's temperature sensor, a `cpu-thermal` zone with only the critical trip at 110 °C and empty cooling maps, and the PWM1 node with the fan pin's state, but no fan: a distribution kernel reads the temperature and never changes the fan, which stays at whatever speed the firmware handed over ([`RPI5_FAN_OS_PERCENT`](../rpi-uboot-build/README.md), 50 % by default). Measured on a Pi 5 with the active cooler at that fixed speed: 83 to 85 °C with four cores busy, close to the point where the SoC throttles. The file adds what Raspberry Pi's own tree has (`bcm2712-rpi-5-b.dts`, node `cooling_fan`):

- `fan: fan`, `pwm-fan` on `<&rp1_pwm1 3 41566 PWM_POLARITY_INVERTED>` (channel 3, 24 kHz, inverted), `cooling-levels = <1 75 125 175 250>` (of 255).
- Four active trips in the `cpu-thermal` zone, at 50, 60, 67.5 and 75 °C with 5 °C hysteresis, mapped to cooling states 1 to 4; the critical trip maps to state 4 too.

The lowest level is 1, not Raspberry Pi's 0: for 0 the `pwm-fan` driver disables the PWM, and the upstream RP1 PWM driver then drives the pin low, so an inverted fan would run at full speed. At 1 the PWM stays on and the pin is high all but 1/255 of the time. Raspberry Pi's tachometer properties (`rpm-regmap`, `rpm-offset`) are left out: upstream's `pwm-fan` has none (the RP1 PWM driver in review reads the tachometer through an auxiliary device, without a node).

What a kernel needs: the RP1 PWM driver (`pwm-rp1`, `PWM_RASPBERRYPI_RP1`; in review upstream, carried by Fedora since its 7.3 kernel), `pwm-fan` (`SENSORS_PWM_FAN`), the sensor driver (`bcm2711_thermal`, `BCM2711_THERMAL`) and the RP1 clock driver. A kernel without the PWM driver (Debian's 7.3 from backports) finds the temperature but leaves the fan as the firmware handed it over: the PWM node's pin state is applied only when its driver binds. When the drivers load, `pwm-fan` starts at the highest level and the thermal zone sets the level from the temperature within a second. At reboot and power-off `pwm-fan` disables the PWM, so by the drivers' code the fan runs at full speed until the firmware takes it over again (not yet seen on a board; `fan-shutdown-percent` would set a speed for that time instead).

Pi 3 and Pi 4 have no fan the board drives (a fan there runs from the 5 V pin, or from a GPIO pin or a HAT of the user's choice, described by an overlay), so their trees get nothing.

## `rpi5-thermal-pwm.dtsi`: sensor, zone and PWM for trees before Linux 7.4

Linux 7.3 has none of the nodes the fan needs. This file adds them as Linux 7.4 has them, with the same labels and properties (Fedora's 7.3 kernel carries the same nodes in its own Pi 5 tree): the AVS monitor with the `brcm,bcm2711-thermal` sensor, the `cpu-thermal` zone, the RP1's `rp1_pwm1` node (`raspberrypi,rp1-pwm`) and the fan pin's state, enabled. The script includes it only when the pinned tree has none of the three (`rp1_pwm1`, `cpu_thermal`, `fan_pwm_default_state`), builds without it when it has all three, and fails when it has only some. With `RPI_DT_TAG` at `v7.4-dts` or later the file is no longer used and can be deleted; the trees built from 7.3 with it and from 7.4 without it have the same fan, sensor and PWM nodes.

## When upstream adds the node

The script fails when upstream's `rp1-common.dtsi` gets a node at `serial@40030000`. Then drop our node from `rp1-uart0.dtsi`, point the aliases and `__overrides__` at upstream's node (check its compatible works with the RP1 driver holding the registers, see above), and update the `UPSTREAM.md` row.

It fails likewise when one of upstream's Pi 5 files gets a `pwm-fan` node or `cooling-levels`: then compare upstream's fan with ours (lowest level, trips), drop `rpi5-fan.dtsi` or keep only what upstream lacks, and update the `UPSTREAM.md` row.
