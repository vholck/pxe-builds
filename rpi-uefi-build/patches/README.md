# Source patches

Patch files for EDK2 itself, applied by `build.sh` to the EDK2 checkout of every model (the Pi 3 and Pi 4 share one, the Pi 5 port has its own):

- `edk2/*.patch`

Patch files for `edk2-platforms`, applied by `build.sh` before each build:

- `common/*.patch` for every model
- `rpi3/*.patch`, `rpi4/*.patch`, `rpi5/*.patch` for one model

Patch files for Trusted Firmware-A, the first stage of the firmware image of every model (`/build/arm-trusted-firmware` for the Pi 3 and Pi 4, `/build5/arm-trusted-firmware` for the Pi 5, pinned by `RPI5_TFA_TAG` and `RPI5_TFA_COMMIT`), applied by `build.sh` before it builds that stage: first [tfa/patches](../../tfa/) at the repository root for every model (shared with rpi-uboot-build), then for one model:

- `rpi5-tfa/*.patch` (the Pi 5)

With `RPI5_TFA_TAG` empty the Pi 5 builds the submodule of `RPI5_UEFI_REF`, with these patches, and the Pi 3 and Pi 4 keep the port's prebuilt files, without them.

Pi 3 and Pi 4 are built from the `edk2-platforms` of pftf/RPi4 (`/build` in the build image, pinned by `PFTF_REF`), the Pi 5 from the `edk2-platforms` of the Pi 5 port (`/build5`, pinned by `RPI5_UEFI_REF`). A `common` patch has to apply to both.

Patch files for iPXE, applied by the `Dockerfile` before it builds the Pi 3 and Pi 5 Ethernet drivers:

- `ipxe/*.patch`, made with `git diff` at the iPXE commit pinned by `IPXE_REF` (the one ipxe-build builds)

Create a patch with `git diff` inside `/build/edk2-platforms` (Pi 5: `/build5/edk2-platforms`) of the build image, at the pinned commit. `build.sh` uses `git apply --check`: a patch that no longer applies fails the build instead of being skipped silently.

`.gitattributes` marks `*.patch` as `-text` so git never converts their line endings; some EDK2 sources use CRLF and a converted patch no longer applies.

## Current patches

### `common/0001-reset-when-nothing-boots.patch`

Makes a Pi that found nothing to boot start over by itself. Upstream, when every boot option has failed, the firmware prints `No bootable option or device was found. Press any key to enter the Boot Manager Menu.` and waits for a key without a time limit. A Pi without keyboard and disk then stays there for good, for example after the boot server was unreachable once, or after the netboot.xyz menu timed out and iPXE handed back to the firmware. With the patch the firmware waits 10 seconds for a key and then resets; a key still opens the Boot Manager Menu.

### `common/0002-boot-order-pxe-disks-http.patch`

Sorts the boot options, every boot, in this order: network boot through PXE, then the local devices (USB, SD, NVMe), then HTTP boot, then the applications built into the firmware (setup screen, shell). Upstream keeps the order in which the options were created, and that depends on which devices the firmware found when: on a Pi 3 it was PXEv4, HTTPv4 and only then a disk. When iPXE hands back to the firmware (netboot.xyz "Boot from local hdd"), the firmware goes on to the next option, so the disk only came after HTTP boot had waited about a minute for an HTTP boot server that a PXE network does not have.

HTTP boot stays available, last among the boot devices: on a network that offers it instead of PXE it still boots, and on a PXE network it no longer stands between iPXE and the disk. If HTTP boot came before the disk on a network that does answer it, it would most likely serve the same iPXE menu again, the loop that `ipxe/0003` and `EFI_DOWNGRADE_UX` removed. Options of the same kind keep their relative order. An order set in the setup screen does not survive a reboot anyway when the firmware comes over TFTP, so the patch takes nothing away there.

The patch also keeps the network first when a disk is present at start-up: the firmware may create the disk's option before the network ones (on the Pi 3 the stick was `Boot0001`, PXE `Boot0002`), and in upstream's order the disk would then boot before the network.

Tested on a Pi 3 (2026-11-20): without a disk the options are PXEv4, HTTPv4, UiApp, Shell, and the network boot is unchanged; with a USB stick, PXEv4, the stick, HTTPv4, UiApp, Shell; "Boot from local hdd" started GRUB from the stick 12 s after iPXE left, without HTTP boot in between (before: HTTP boot first, 60 s). The same on a Pi 4 (2026-11-20): PXEv4, the stick, HTTPv4, UiApp, Shell; GRUB 1 s after iPXE left. Not yet run on a Pi 5, whose firmware is built from a separate tree with the same `PlatformBm.c`.

### `common/0003-fdtdxe-publish-fdtfile-variable.patch`

Publishes the UEFI variable `FdtFile` (vendor GUID `eedf58fc-1b9b-4ab0-8b6b-954d79d6b052`, boot services only, ASCII without a terminating NUL): the path of the board's upstream Linux device tree in the layout distributions use, for example `broadcom/bcm2711-rpi-4-b.dtb`. The names and the board table are those of U-Boot's `fdtfile` (`board/raspberrypi/rpi/rpi.c`, Pi 5 D0 stepping included), and rpi-uboot-build publishes the same variable, so a boot script reads it the same way under both firmwares (iPXE: `${efi/FdtFile:string}`) and loads the tree an OS needs with `fdt`. The firmware itself still hands over Raspberry Pi's tree or ACPI, unchanged (the upstream tree only with the build setting `UEFI_DT=upstream`, [README.md](../README.md)).

The variable is set in `FdtDxe` at ReadyToBoot (variable services are certainly up by then) and in every system table mode, also ACPI only, where `FdtDxe` otherwise does nothing. Boards without an upstream tree (Pi 1 and 2, unknown revision codes) get no variable. The patch uses only what both source trees share (the firmware protocol's `GetModelRevision`, the runtime services from the entry point), so one patch applies to both.

### `rpi4/0002-rpi4-fdt-size-128k.patch`

Sets `PcdFdtSize` to 128 KB (0x3e0000 to 0x400000) in `RPi4.dsc`, as the Pi 5 port does in `RPi5.dsc`. Upstream leaves the Pi 4 at the 64 KB default of `RaspberryPi.dec`, while pftf/RPi4's `config.txt` and the memory comment in `RPi4.dsc` give the device tree 128 KB (`device_tree_end=0x400000`). EDK2 maps only `PcdFdtSize` bytes and `FdtDxe` reads the tree from there, so a tree larger than 64 KB would be read partly from unmapped memory. The Pi 4 tree is 56 KB before the firmware adds its overlays and `/chosen` (2026-11-22), so the 64 KB window was close to full. The range 0x3f0000 to 0x400000 is used by nothing else (RAM starts at 0x400000). `build.sh` reads the size from the `.dsc`, so `config.txt` now ends the tree at 0x400000, as upstream's does.

### `rpi3/0001-rpi3-onboard-ethernet-and-boot-policy.patch`

Makes the Pi 3 firmware able to network boot from its onboard Ethernet. Two additions to `RPi3.dsc` / `RPi3.fdf`:

- **Onboard Ethernet driver.** EDK2 has no driver for the Pi 3's USB Ethernet chip (LAN9514 on the 3B, LAN7515 on the 3B+). The patch embeds `/build/ipxe-usbnic.efi` in the firmware image. That file is iPXE built as a UEFI driver with only the `smsc95xx` and `lan78xx` drivers, talking to the chip through the firmware's USB stack (`USB_HCD_USBIO`, as in iPXE's own `rpi` configuration). The `Dockerfile` builds it from the commit in `IPXE_REF`.
- **Boot manager policy driver** (`BootManagerPolicyDxe`). The Pi platform code asks this driver to connect the network devices before it lists boot options. The Pi 4 platform includes it, the Pi 3 platform does not; without it the firmware prints `Failed to locate gEfiBootManagerPolicyProtocolGuid`, finds nothing to boot, and resets in a loop.

Seen on a Pi 3B before the patch: `BdsDxe: No bootable option or device was found` (also with the April 2026 build from pftf/RPi3). With both additions the firmware gets a DHCP lease, answers ping from the UEFI Shell, and boots through iPXE to the netboot.xyz menu. With only the Ethernet driver the Shell has working network but the firmware still does not boot from it.

### `rpi5/0001-rpi5-onboard-ethernet.patch`

Makes the Pi 5 firmware able to network boot from its onboard Ethernet. The EDK2 port for the Pi 5 has no Ethernet driver (its README lists "RP1 Ethernet" as not working), so the unpatched firmware ends at `No bootable option or device was found` on a Pi without a disk. Two additions:

- **Onboard Ethernet driver** (`RPi5.fdf`). Embeds `/build5/ipxe-rp1gem.efi` in the firmware image: iPXE built as a UEFI driver with the RP1 Ethernet driver that `ipxe/0002` adds. The `Dockerfile` builds it from the commit in `IPXE_REF`.
- **MAC address** (`RpiPlatformDxe`). The Raspberry Pi bootloader leaves the Ethernet controller's address registers empty. When the firmware's RP1 bus driver has found the chip, the platform driver asks the VideoCore firmware for the board's MAC address and writes it into the controller, where a network driver expects to find it. Seen on a Pi 5 before this was added: the driver came up as `00:00:00:00:00:00`, received packets, and DHCP got no answer.

Seen on a Pi 5 (8 GB, revision `d04170`) with both additions: DHCP lease with the board's own MAC, the iPXE of [ipxe-build](../../ipxe-build/) over TFTP, `boot.ipxe`, the netboot.xyz menu. The firmware's own `PXE over IPv4` boot option works through the same driver.

### `rpi5/0002-rpi5-console-on-the-gpio-header.patch`

Gives the Pi 5 firmware a console on GPIO 14 and 15, where the Pi 3 and Pi 4 have theirs. On a Pi 5 these pins belong to UART0 of the RP1 chip, which sits behind PCIe; the port's only serial port is the debug UART on the 3-pin connector. Two parts:

- **Serial port driver** (`Rp1UartDxe`, new). When the firmware's RP1 bus driver has found the chip, the driver sets up UART0 (a PL011, clocked from the RP1's 50 MHz crystal), connects GPIO 14 and 15 to it, with a pull-up on the receive pin, and publishes it as a second serial port with a device path of its own. Characters received with an error flag are dropped, so the line going low at a reset or when a cable is plugged in is not taken for a key press.
- **Boot manager** (`PlatformBootManagerLib`). Lists the new port in the console variables next to the existing one, prints the boot prompt on it, and starts the RP1 bus driver before the consoles are connected. The last point is needed: left to the normal order, the RP1 is started after the console phase, and a terminal that appears then is not made a console any more (seen: the terminal's start-up sequences on the cable and nothing after them).

The pins are taken only when the device tree from the Raspberry Pi firmware names this UART `serial0` and enables it, which is what `enable_uart=1` in `config.txt` does (`build.sh` writes that line). Without it the driver does nothing and the pins stay free for a HAT. The driver also does nothing when the RP1's UART clock is not in its power-on state.

The patch by itself puts only the console on the pins, starting with the boot prompt; `rpi5/0003` adds the firmware's diagnostics. The existing console on the debug UART is unchanged; both are active.

An earlier attempt made the RP1 UART the firmware's only serial port: the firmware then hangs right after `RPI_EFI.fd` is loaded, because it prints long before the RP1 can be reached.

### `rpi5/0003-rpi5-diagnostics-on-the-gpio-console.patch`

Puts the firmware's diagnostics (errors and warnings, or everything in a `debug` build) on the GPIO console as well, including what was printed before that console existed. Without it they appear only on the debug UART, because the library they are printed through has to work from the first instruction, long before the RP1 can be reached.

- **Serial port library** (`Rpi5SerialPortLib`, new; replaces `PL011SerialPortLib` for every module except `SerialDxe`). It drives the debug UART as before and also keeps a copy of what it prints: in a 64 KiB record until the GPIO port is up, on the GPIO port directly afterwards. The record sits at a fixed address, the first 64 KiB of system RAM (`0x400000`), because the library is linked into every module separately and the first of them runs before there is any other way to share data. The instance linked into the first module (SEC) starts an empty record at each boot.
- **Memory map** (`RaspberryPiMem.c`). Reserves those 64 KiB, so neither the firmware's allocator nor an operating system uses them.
- **`Rp1UartDxe`.** When the GPIO port is ready it prints the record between two marker lines, then hands the port's address to the library. At ExitBootServices it switches the copy off: the RP1 and the memory belong to the operating system from there on.
- **`SerialDxe` keeps the stock library.** It carries the console text for the debug UART. The GPIO port has a console of its own; a copy would print every character there twice.

```
--- UEFI firmware EDK2-DEV: earlier output, replayed ---
UEFI firmware (version EDK2-DEV built at 21:01:50 on Nov 18 2026)
Failed to get Asset Tag: Not Found
--- end of replay, live from here ---
```

The markers are there because the replayed lines are not printed when they happened: in a timed capture they all carry the time of the replay. If more was printed than the record holds, the second marker says how many bytes are missing. Messages of Trusted Firmware-A are added by `rpi5-tfa/0001` and `rpi5/0004`.

Tested on a Pi 5: the replay and live diagnostics on the GPIO cable, console text printed once, and the Debian 13 installer started from this firmware (the kernel's `Exiting boot services` and the installer's first screen).

### `rpi5/0005-rpi5-gpio-uart-as-the-os-console.patch`

Raspberry Pi's own Pi 5 tree (handed over by default, `UEFI_DT=firmware`) names the debug connector's UART as the console (`stdout-path = "serial10:115200n8"`), while Raspberry Pi's Pi 3 and Pi 4 trees name `serial0`, the UART on GPIO 14 and 15, which is `serial0` on the Pi 5 too. `FdtDxe` changes it to `serial0:115200n8` when that UART is enabled (`enable_uart=1`, applied by the Pi firmware when it loads the tree), the same rule as rpi-uboot-build's `rpi5/0021`. A tree that names another UART (the upstream trees name `serial0` already) is left alone, and ConsolePrefDxe still removes `stdout-path` when a display is the main console. Tested on a Pi 5 (2026-11-23): Alpine's `linux-rpi` had its console on `ttyAMA10` before, `ttyAMA0` (GPIO) with the patch, login on the serial cable.

### `rpi5/0006-rpi5-run-the-fan.patch`

Ours. Makes the firmware drive the fan of a Pi 5 or CM5, with the same behaviour and setting as U-Boot's `rpi5/0022` ([../../rpi-uboot-build/patches/README.md](../../rpi-uboot-build/patches/README.md)). The fan connector takes its speed signal from RP1 GPIO 45, active low; the Raspberry Pi bootloader drives that pin high after it has probed the fan, and the port has no fan code (its README lists "RP1 PWM: not working, fan control"), so the fan stood still until an operating system with a fan driver ran.

The patch adds a driver, `Platform/RaspberryPi/RPi5/Drivers/Rp1FanDxe`, that waits for the RP1 bus driver. `RPI5_FAN` (`build.env`) becomes its mode; `build.sh` writes it and the two temperatures into the `DEFINE` lines of the driver's `.inf`:

- `ramp` (default, mode 2): channel 3 of the RP1's PWM1 block drives the pin, set up as Raspberry Pi's kernel does (50 MHz clock, 24 kHz, inverted), and a timer sets the duty from the SoC's temperature sensor every two seconds: off below `RPI5_FAN_START_TEMP`, 30 % there, rising in a straight line to full speed at `RPI5_FAN_MAX_TEMP`, off again 5 degrees below the start. Without a valid reading, or without a timer, the fan runs at full speed.
- `on` (mode 1): the pin is an output driven low, full speed from then on.
- `firmware` (mode 0): the driver does nothing.

At ExitBootServices nothing adjusts the fan any more, so in `ramp` mode it is left at `RPI5_FAN_OS_PERCENT` (build.sh writes all four `DEFINE` lines of the driver from [build.env](../../build.env); CI checks that the patch's defaults equal build.env) for the operating system: the PWM keeps that duty, or, for 100, the pin is driven low. A fan driver takes the fan over; a system without one keeps the fan at that speed instead of none (a kernel without a driver for the PWM leaves it running: see the U-Boot patch `rpi5/0022`, where this was measured). The Pi 500 has no fan connector and is left alone (board revision type `0x19`). The driver prints at information level only, so the default `warn` build shows nothing.

The fork's `experimental-dwc2` branch (unreleased) goes another way: a fixed duty while the firmware runs and an ACPI thermal zone through which the operating system sets the fan ([UPSTREAM-TRACKING.md](../../UPSTREAM-TRACKING.md)).

Tested on a Pi 5 B with the active cooler, no serial or HDMI cable (2026-12-10, CI build, `ramp` with the defaults): after ten minutes waiting in iPXE, Raspberry Pi OS found 55.7 °C at 15 s uptime and its fan driver took over (1700 rpm); Fedora CoreOS 45, which has no fan driver, boots as before (running, no failed units) and finds GPIO 45 an output that reads low. The duty and the fan speed while the firmware waits were not read under UEFI (under U-Boot they were, with the same register values). Not tested: `on` and `firmware` under UEFI, a CM5, a Pi 500.

### `rpi5/0007-rpi5-rtc-build-time-from-source-date-epoch.patch`

Ours, after EDK2's own change to `VirtualRealTimeClockLib` (the Pi 3's and Pi 4's clock library). When the firmware finds no valid time (a Pi 5 without an RTC battery), the port's `RpiRtcLib` sets the clock to a time compiled in as `BUILD_EPOCH`. The port takes it from ``date +%s``, so every build gave a different `RealTimeClock.efi`, and with it a different `RPI_EFI.fd`, from the same sources. The patch takes it from `SOURCE_DATE_EPOCH`, as `VirtualRealTimeClockLib` does since EDK2 commit `fe5210821190`; when that variable is not set, EDK2's `build` sets it to the time the build starts (commit `fcc568ca6e82`, in the port's EDK2), so the clock then starts at the build time. CI sets it to the time of the commit ([README of the repository](../../README.md#building)), so the clock of a CI build starts there. With the same `SOURCE_DATE_EPOCH`, two builds give the same `RPI_EFI.fd`.

With another `SOURCE_DATE_EPOCH` two more modules differ, because GCC takes `__DATE__` and `__TIME__` from it: `PeilessSec.efi` (prints both) and `PlatformSmbiosDxe.efi` (its BIOS release date is `__DATE__`, so it changes with the day only).

Trusted Firmware-A's `Built :` line (BL31, in the same `RPI_EFI.fd`) also takes its time from `__TIME__` and `__DATE__`; it is built before EDK2's `build` runs, so without the variable it holds its own compile time. The iPXE driver in the image holds one too (the version of its EFI driver binding, in steps of 64 seconds); it is compiled when the build image is built, so the variable must be given there as well.

Tested by building only, not on a Pi 5: with the variable set (twice the same value, once another) and without it (two builds; each has its own start time in `RealTimeClock.efi`). With the variable set as CI does, two builds from two separately built images gave the same `RPI_EFI.fd` for the Pi 3, Pi 4 and Pi 5 (2026-12-23). See [UPSTREAM-TRACKING.md](../../UPSTREAM-TRACKING.md) for the existing work.

### `rpi5-tfa/0001-rpi5-record-boot-messages-for-the-gpio-console.patch` and `rpi5/0004-rpi5-keep-the-record-started-by-tf-a.patch`

Put the boot messages of Trusted Firmware-A (BL31) on the GPIO console too. BL31 is the first code of the firmware image; it prints its version lines on the debug UART and then starts the UEFI firmware. It has its own console code, so `rpi5/0003` did not see those lines.

- **`rpi5-tfa/0001`** (Trusted Firmware-A). Adds a second console that writes into the record `rpi5/0003` introduced (same address, same layout), and starts that record, since BL31 runs first. Only boot messages are recorded; at runtime BL31 does not touch the record. It also maps the record's memory for BL31 and raises two table limits for that.
- **`rpi5/0004`** (UEFI). The first UEFI module no longer empties the record when BL31 has marked it as started in this boot; it clears the mark, so a record left over from an earlier boot is still thrown away.

The replay then starts with BL31's lines:

```
--- UEFI firmware EDK2-DEV: earlier output, replayed ---
NOTICE:  BL31: v2.13.0(release):000fe22-dirty
NOTICE:  BL31: Built : 21:45:51, Nov 18 2026
UEFI firmware (version EDK2-DEV built at 21:45:55 on Nov 18 2026)
ReplaceTableEntry: splitting block entry with MMU disabled
Failed to get Asset Tag: Not Found
--- end of replay, live from here ---
```

BL31 flushes every write to the record from the data cache. The UEFI firmware starts with the MMU and the caches off and continues the record in RAM; without the flush BL31's cached copy of the record's header later replaced what UEFI had written, and UEFI's first line (its banner) was missing from the replay (seen on the first test build).

Tested on a Pi 5: the replay as above after a power-off boot, twice, and the Debian 13 installer started from this firmware. `-dirty` in BL31's version is the patch itself. The `ReplaceTableEntry: splitting block entry with MMU disabled` line is EDK2's own and not a fault. Its MMU code prints it when it has to split a large page-table entry that is in use and covers the page tables or the code doing the split; it then switches the MMU off for that one update. It is not caused by the 64 KiB these patches reserve: a test build that reserved a full 2 MiB, so that the system RAM started on a large-page boundary as before, printed the same line.

### `ipxe/0002-rp1-ethernet-driver-for-uefi.patch`

Adds a UEFI driver for the Ethernet controller of the Pi 5 to iPXE (`rp1gem`). The controller is a Cadence GEM inside the RP1 chip, which sits behind PCIe. iPXE already has a Cadence GEM driver (`cgem`), but only for boards that describe the controller in a device tree. The patch:

- splits `cgem`'s probe into bus-independent functions (`cgem_alloc`, `cgem_register`, `cgem_unregister`), with the device-tree probe as one caller;
- adds `drivers/net/efi/rp1gem.c`, the other caller. It attaches to the handle on which the firmware's RP1 bus driver publishes its bus protocol, asks that protocol where the RP1 peripherals are mapped, and drives the controller at offset `0x100000`. The firmware's own driver keeps the PCI device; this driver uses the PCI I/O protocol only to get DMA buffers the chip can reach;
- does not reset the PHY for this controller. The PHY keeps the setup the Raspberry Pi bootloader gave it (clock delays, negotiated link); the U-Boot port needed a patch for the same reason;
- takes the hardware address from the controller's registers when no device tree supplies one;
- parks unused priority transmit queues on a spare descriptor. Harmless where there are none (the RP1 reports none).

The driver keeps the speed setting the bootloader left in the controller, which is the speed of the link the Pi was just booted over. A link that comes back at another speed afterwards (a different switch port without a power cycle) is not followed.

### `edk2/0001-dhcp4-transmitreceive-timeout-wrap.patch`

A patch to EDK2 itself (`NetworkPkg/Dhcp4Dxe`), applied for every model. Without it the firmware can stop at the start of PXE boot with

```
>>Start PXE over IPv4.

Synchronous Exception at 0x...
PC 0x... (0x...+0x00007A6C) [ 0] Dhcp4Dxe.dll
PC 0x... (0x...+0x00009894) [ 1] UefiPxeBcDxe.dll
```

and stay there until a power cycle. Seen on a Raspberry Pi 3B three times in about 60 warm restarts, each time on a restart after a booted Linux, never in 30 restarts without one in between, and never from power-on.

The cause, read in the source and matched with the dump of a build with symbols (the fault is in `EfiDhcp4TransmitReceive`, `Dhcp4Impl.c` line 1648, called from `PxeBcDhcp4Discover`, the request PXE boot sends to port 4011 after a ProxyDHCP offer without a file name):

- `EfiDhcp4TransmitReceive` waits for answers in a loop that polls `Instance->UdpIo` for as long as `Instance->Timeout` is above zero.
- The driver's timer (`DhcpOnTimerTick`, once a second) counts `Instance->Timeout` down for every instance, without looking whether it is already zero. When it reaches zero the transaction is finished and `Instance->UdpIo` is freed and set to NULL.
- If two ticks run back to back, because the loop's `Poll` held the task priority for longer than a tick period, the first ends the transaction and the second wraps the unsigned `Timeout` from 0 to 0xFFFFFFFF. The loop then sees a non-zero `Timeout` and calls through the NULL `UdpIo`.
- The registers of the dump show it: `X1` holds the `Timeout` just loaded, `0xFFFFFFFF`; `X0` holds instruction words, because the firmware image is loaded at address 0 on a Pi and reading through the NULL pointer returns the code that lives there (the value differs between Trusted Firmware-A versions for the same reason).

On a Pi 3 the poll can take that long because the firmware's USB host driver waits out a timeout for each empty poll of the Ethernet chip (see `ipxe/0005`); that is also why the fault needs a slow moment and is rare.

The patch:

- `Dhcp4Io.c`, `DhcpOnTimerTick`: an instance whose `Timeout` is zero is not counted down.
- `Dhcp4Impl.c`, `PxeDhcpDone`: sets `Timeout` to zero when a transaction ends for another reason than the timer (a receive that could not be restarted), and the polling loop also stops when `UdpIo` is NULL.
- `Dhcp4Driver.c`, `DhcpInitProtocol`: `Timeout` starts at zero (the instance is allocated without clearing).

Our own change; upstream has no fix (no commit to `NetworkPkg/Dhcp4Dxe` after the pinned EDK2, and the related open report, edk2 issue 12390 with PR 12542, is about another structure). It applies unchanged to the EDK2 of the Pi 5 port.

Tested on a Raspberry Pi 3B (1 GB), 2026-11-30, the firmware image built from this tree (with `ipxe/0005`), in the loop that had shown the fault: a restart, Debian booted, a restart, Raspberry Pi OS booted, a restart, twelve times in a row. 12 of 12 runs passed, all 36 restarts reached the netboot.xyz menu, and the systems started as fast as with `ipxe/0005` alone (Debian 47 or 48 s, Raspberry Pi OS 54 s from the iPXE shell to SSH). Before the patch, the same loop stopped once in 24 restarts after a booted Linux. The fault is rare, so this shows that the patch does no harm and that the loop did not hit the fault again; it does not prove that it can never come back. Not tested: the Pi 4 and Pi 5 (the patch applies to their EDK2 builds too).

### `ipxe/0001-efi-snp-receive-without-extra-poll.patch`

Makes downloads through the Pi 3 Ethernet driver about three times faster. The driver hands packets to whatever runs next (the iPXE of [ipxe-build](../../ipxe-build/), or any other UEFI network client) through UEFI's network interface. iPXE polled the network chip again on every single packet it handed over, and on this USB path a poll that finds nothing waits for a timeout. The patch polls only when no packet is queued.

Measured on a Pi 3B, 42 MB over HTTP from the iPXE of ipxe-build: 117 s without the patch, 38 to 43 s with it. For comparison: 10 s when the driver's own iPXE does the download, 4.5 s under U-Boot. Collecting several packets per poll was also tried and made it worse (171 s, with stalls).

### `ipxe/0003-efi-snp-wait-for-link-at-initialize.patch`

When the firmware opens the network device (`Initialize` of UEFI's network interface), the driver now waits up to 5 s for the link before it returns. The firmware's PXE and HTTP boot check the link once, right after opening the device, and give up silently if it is down; only a driver with the Adapter Information Protocol gets a longer wait from them, and iPXE has none. On a Pi 5 the link renegotiates when the firmware starts the RP1 (`MnpSyncSendPacket: No network cable detected` right after every reset), so at the first boot option it is still down.

This mattered once the driver stopped offering a boot option of its own (`EFI_DOWNGRADE_UX` in the [Dockerfile](../Dockerfile)). Upstream's driver adds "UEFI PXEv4 (MAC:...)", which runs iPXE inside the firmware and waits for the link itself; the firmware's own PXE client adds a second "UEFI PXEv4 ... 2". With both, iPXE handing back (netboot.xyz's "Boot from local hdd") led to the second option and the menu again, before any local disk. Without the driver's option and without this patch, the firmware's PXE option failed silently at every boot, HTTP boot reported `Could not detect network connection`, and the Pi reset in a loop.

Tested on a Pi 5 (2026-11-19): the boot options are UiApp, one "UEFI PXEv4", "UEFI HTTPv4" and the shell; a power-off boot reaches the menu through `>>Start PXE over IPv4` (4 s after the boot prompt), and "Boot from local hdd" goes on to `>>Start HTTP Boot over IPv4` instead of the menu. The firmware's own DHCP makes the menu come about 4 s later than through the driver's option. A cable that is unplugged costs 5 s each time a boot option opens the device.

### `ipxe/0004-cgem-larger-receive-ring.patch`

Raises the receive ring of iPXE's Cadence GEM driver (`cgem.h`, used by `rp1gem` for the Pi 5's Ethernet) from 8 to 64 descriptors, from 12 KB to 96 KB of receive buffers. With 8, the ring overflowed when a server sent a TCP window's worth of frames, frames were dropped and TCP slowed down after each loss, so downloads under the Pi 5's UEFI firmware ran at 0.2 to 0.9 MB/s and very large files almost stalled. U-Boot's own driver is not affected.

Tested on a Pi 5 (2026-11-21), the same HTTPS files from the iPXE shell under UEFI: Fedora CoreOS kernel (17.3 MB) 95.3 s before, 0.9 s after; its initramfs (98.3 MB) 114.6 s before, 3.4 s after; Flatcar's initrd (363 MB) about 1 % a minute before, 11.5 s after.

### `ipxe/0005-smsc-usb-zero-length-bulk-in-for-usbio.patch`

Makes a receive poll of the Pi 3's USB Ethernet chip that finds no frame return at once, instead of waiting for a timeout. It applies to the LAN9514 of the 3B (`smsc95xx`) and the LAN7515 of the 3B+ (`lan78xx`), and only when iPXE is built with the EFI USB I/O pseudo-host controller (`USB_HCD_USBIO`), as the driver embedded in the Pi 3 firmware is.

The mechanism: iPXE's drivers tell the chip to answer a receive request with a NAK ("not now") when no frame is waiting (the `BIR` bit in `HW_CFG`, `USB_CFG0` on the LAN78xx). With iPXE's own USB host controller drivers that costs nothing: the request stays pending in the hardware until a frame comes. Through the firmware's USB I/O protocol, iPXE can only make one synchronous transfer per poll, with a timeout of 1 ms. A NAKed transfer does not complete, so every empty poll runs into that timeout. The Pi 3 firmware's USB host driver (`DwUsbHostDxe`) waits for it in a busy loop, its timer ticks every 10 ms so the timeout lasts up to 10 ms, and it then aborts the transfer. Downloads ran at about 0.9 MB/s (about 10 MB/s under U-Boot on the same board). Aborted transfers show up as `Wait4Chhltd: Channel 3 HCINT 0x401 IgnoreAck` (data toggle error) and can lose a frame. A firmware with a 1 ms timer tick made downloads 3 to 5 times faster but printed that line about 70 times as often, so the timeouts have to go, not only get shorter.

The patch:

- **`smscusb.h`**: defines `SMSCUSB_BULK_IN_NAK`, 0 when the build includes `USB_HCD_USBIO`, otherwise 1 (upstream's behaviour). Builds with iPXE's own host controller drivers keep the NAK, which is free there; a zero-length answer would only add a completion per bus cycle.
- **`smsc95xx.c`, `lan78xx.c`**: set or clear `BIR` from that value. With `BIR` clear, the chip answers an empty poll with a zero-length packet; `DwUsbHostDxe` completes it as a normal transfer of 0 bytes, and iPXE's USB I/O code hands the buffer to the driver with length 0.
- **`smsc95xx.c`, `smsc75xx.c`** (the receive handler of `smsc75xx` is also the one of `lan78xx`): a buffer of length 0 is put back on the endpoint's list of free buffers, without an error count or message, and the next poll queues it again. Before, a short buffer was counted as an `underlength` receive error. This part applies to every build; a zero-length packet never carries a frame.

iPXE's USB I/O code (`usbio.c`) is unchanged: it already completes a successful transfer of 0 bytes as a buffer of length 0.

Not in this patch: reading several frames per transfer ("turbo mode": `HW_CFG_MEF` and `HW_CFG_BCE` with `BURST_CAP` on the LAN95xx, as U-Boot's and Linux's drivers do). That needs larger receive buffers and a receive handler that splits one buffer into several frames, and is a separate step.

Our own change. U-Boot's drivers never set `BIR` for the LAN95xx and clear it for the LAN78xx (`drivers/usb/eth/smsc95xx.c`, `lan78xx.c`). Linux's drivers set it, as iPXE does: Linux keeps its receive requests pending in the host controller, where a NAK costs nothing. Nothing on this was found in iPXE's issues or pull requests, and iPXE's master still sets `BIR` (checked 2026-11-29).

Tested on a Raspberry Pi 3B (1 GB, LAN9514), 2026-11-30, the firmware image built from this tree, against the image without the patch on the same board the evening before. The systems are fetched by iPXE over NFS (kernel and initramfs: Debian 91 MB, Raspberry Pi OS smaller); times are from typing the `chain` command in the iPXE shell until the system answers SSH, with the part before the kernel's first line in brackets:

| | without the patch | with the patch | under U-Boot, for scale |
|---|---|---|---|
| Debian arm64 (Linux 7.3) | 248 to 335 s (five runs) | 48 s (24 s) | 37 s |
| Raspberry Pi OS (Linux 6.18) | 82 to 162 s (five runs) | 54 s (12 s) | 46 to 48 s |
| netboot.xyz menu after a restart | 51 to 56 s | 38 to 42 s | 40 to 44 s |
| `Wait4Chhltd: ... IgnoreAck` lines of the firmware during the whole test run | 6 | 2 | none |

Both systems then ran as before (regression test: running, no failed units, address and lease, display, CPUs offline and online). A 1 ms timer tick for the firmware (`PcdTimerPeriod`) was tried instead of this patch: the systems started in 76 s and 63 s, but the firmware logged 433 `Wait4Chhltd` lines and its own start got slower (57 to 84 s to the menu), because the timeouts were only shorter, not gone. Not tested: a Pi 3B+ (LAN7515, the `lan78xx` part).

## Not patches

- The 3 GB RAM limit is a firmware setting, changed through `UEFI_RAM_LIMIT_3GB`.
- The earlier per-device build that compiled a MAC address into the firmware is gone; the fallback above replaces it and needs no per-device data.

### Console lines that are not faults

The default `warn` build prints the error messages of upstream drivers. Some of them appear on every boot of a Pi without an SD card or monitor. They are left as upstream prints them:

- **Pi 3: `Data Stage Error for device 0x1: 0x2` and `... device 0x2: 0x2`** at the boot prompt. Printed by `Platform/RaspberryPi/Drivers/DwUsbHostDxe/DwUsbHostDxe.c` when the data stage of a USB control transfer fails. `0x2` is `EFI_USB_ERR_STALL`: the device refused a request it does not support. Devices 1 and 2 are the board's LAN9514 hub and Ethernet controller (`0424:9514`, `0424:ec00`), which have no string descriptors; the refused request is most likely the one for the string table. With a USB stick plugged in, `Data Stage Error for device 0x3: 0x40` blocks follow (a few at start-up and again when the firmware opens the stick). Seen with a Kingston DataTraveler on 2026-11-20: the stick was listed, and booted GRUB right after these lines, so they do not mean the stick failed.
- **Pi 5: `Error reported by SDHCI`, `Error interrupt status = 1`, `TRB failed with Device Error` and a dump of the request**, four times, without an SD card. Printed by EDK2's `MdeModulePkg/Bus/Pci/SdMmcPciHcDxe/SdMmcPciHci.c` for every command that fails. Status bit 0 is a command timeout, and the dumps show commands 1, 8, 5 and 55 on slot 0: the driver tries in turn for an eMMC, SD and SDIO card in the empty slot and gets no answer.
- **Pi 5: `RpiFirmwareAllocFb: mailbox transaction error ... 0x80000001` and `Could not start DisplayDxe: Device Error`.** No monitor is connected, so the VideoCore firmware gives the UEFI firmware no framebuffer. With a monitor (tested with an HDMI capture stick that was capturing) the lines are not printed and the console appears on HDMI.
- **Pi 5: `PCIe: Link down (timeout)`.** Nothing is connected to the PCIe connector.
