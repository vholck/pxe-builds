# Trusted Firmware-A patches

Source patches for [Trusted Firmware-A](https://github.com/ARM-software/arm-trusted-firmware) (TF-A), applied to the release pinned by `RPI5_TFA_TAG` in [build.env](../build.env) wherever this repository builds it:

- [rpi-uboot-build](../rpi-uboot-build/): BL31 as the `armstub=` of a Pi 4 and a Pi 5 started through U-Boot;
- [rpi-uefi-build](../rpi-uefi-build/): the first stage of the Pi 3, Pi 4 and Pi 5 UEFI images: BL31 on the Pi 4 and Pi 5, BL1 and a FIP (BL2 and BL31) on the Pi 3 (the Pi 5 image also gets the patches in `rpi-uefi-build/patches/rpi5-tfa`).

Both images take this directory as the named build context `tfa` (`docker build --build-context tfa=tfa ...`). A patch that no longer applies fails the build: when the pinned release contains it, remove the file.

A patch here is either an upstream commit that the pinned release lacks, kept as upstream wrote it (`git format-patch` output, named after the commit subject), or a change of our own that upstream does not have (`git diff` against the pinned release). Each section below says which. Existing work and when each can go: [UPSTREAM-TRACKING.md](../UPSTREAM-TRACKING.md). Why each one exists: [UPSTREAM.md](../UPSTREAM.md).

## `0001-fix-rpi3-restore-the-fip-address-of-the-uefi-memory-map.patch`

Our own change; upstream does not have it (see [UPSTREAM-TRACKING.md](../UPSTREAM-TRACKING.md)).

Upstream commit [`2de6d441bfd2`](https://github.com/TrustedFirmware-A/trusted-firmware-a/commit/2de6d441bfd25a38d17209ee9d86b58bbf6e6101) ("feat(rpi3): use transfer list to carry the event log", in v2.16.0) moved, for builds with `RPI3_USE_UEFI_MAP=1` only, the address where BL1 looks for the FIP from 0x20000 to 0x10000 (and its maximum size from 0x10000 to 0x20000), "to accommodate for increased binary size". In that memory map 0x10000 is where the Raspberry Pi firmware loads the device tree, and the EDK2 Pi 3 image keeps the FIP at 0x20000. BL1 then finds no FIP header and stops; with `DEBUG=0` only the last line shows:

```
NOTICE:  BL1: v2.16.0(release):v2.16.0-dirty
NOTICE:  rpi3: Detected: Raspberry Pi 3 Model B (1GB, Sony, UK) [0x00a02082]
ERROR:   Failed to load BL2 firmware.
```

The patch restores the two values of `lts-v2.14` in `plat/rpi/rpi3/include/platform_def.h`. They are plain definitions, so no build option can override them. v2.16.0's own `docs/plat/rpi3.rst` still shows the FIP at 0x20000 for this map, and its `armstub` target still pads BL1 to 0x20000. The Pi 4 and Pi 5 platforms define the value themselves and use neither BL1 nor a FIP here.

Tested on a Raspberry Pi 3B (1 GB), 2026-11-30, the UEFI image built from this tree: without the patch the board stops as shown above; with it BL1, BL2 and BL31 start (`v2.16.0`), the UEFI firmware boots, and Debian (Linux 7.3) and Raspberry Pi OS (Linux 6.18) run with CPUs 1 to 3 taken offline and back online (1 -> 4).

## Former `0001-fix-rpi-re-enter-the-holding-pen-in-software-on-cpu-off.patch`: in the pinned release since v2.16.0

Upstream commit [`e290b85b6ffd`](https://github.com/ARM-software/arm-trusted-firmware/commit/e290b85b6ffd9af10b1e0df606cb2516109384aa) "fix(rpi): re-enter the holding pen in software on CPU_OFF". This directory carried it unchanged while the pin was `lts-v2.14.15`, which lacks it; it is in v2.16.0, so the patch file is gone. The section stays because it explains the fault and holds the results measured with the patch.

Without the fix, a CPU that Linux stops through PSCI (`CPU_OFF`) on a Raspberry Pi 3 or Pi 4 never starts again: TF-A asks for a warm reset of the core, which their SoCs do not perform, so the core sleeps for good while `CPU_ON` reports success.

```
# echo 0 > /sys/devices/system/cpu/cpu1/online
psci: CPU1 killed (polled 0 ms)
# echo 1 > /sys/devices/system/cpu/cpu1/online
CPU1: failed to come online
CPU1: failed in unknown state : 0x0
```

kexec takes the secondary CPUs offline before it starts the new kernel, so that kernel ran on one CPU. The fix sends the stopped core back into TF-A's waiting loop in software. The code is shared by the Pi 3, Pi 4 and Pi 5 platforms, so the Pi 3 and Pi 5 get it too: on the Pi 3 the fault is the same, on the Pi 5 the warm reset worked, and with the fix it is no longer used.

With v2.16.0 (fix included), CPUs 1 to 3 offline, then online (1 -> 4), and restarts back to the boot menu:

- Pi 3B under UEFI (2026-11-30, 2026-12-02): under Debian (Linux 7.3) and Raspberry Pi OS (Linux 6.18); 20 of 20 restarts from iPXE reached the menu. Under U-Boot the Pi 3 uses the firmware's spin-table stub, not TF-A.
- Pi 4 under U-Boot and UEFI (2026-11-30): under Fedora CoreOS, also after kexec, and Raspberry Pi OS.
- Pi 5 (8 GB) under U-Boot and UEFI (2026-12-02): under Fedora CoreOS, also after kexec, and Raspberry Pi OS; BL31 v2.16.0 on the GPIO console under UEFI.

The results below were measured with `lts-v2.14.15` and the fix as a patch.

Tested on a Raspberry Pi 4 (8 GB, Rev 1.5, 2026-11-29), Fedora CoreOS 45 live (Linux 7.2.11), TF-A `lts-v2.14.15` with the patch, both as the armstub in front of U-Boot and inside the UEFI image:

| | U-Boot | UEFI |
|---|---|---|
| CPUs 1 to 3 offline, then online, three times in a row | pass | pass |
| kexec into the same kernel | 4 CPUs, Ethernet, HDMI, serial console | 4 CPUs, Ethernet, HDMI, serial console |
| CPUs offline and online again after the kexec | pass | pass |

Without the fix (the Pi 4 UEFI port's prebuilt TF-A v2.9, which has the same code): offline works, online fails as shown above.

Tested on a Raspberry Pi 5 (8 GB, 2026-11-29) with the same builds, where the fix replaces a warm reset that worked:

| | U-Boot | UEFI |
|---|---|---|
| Fedora CoreOS 45 live: 4 CPUs, CPUs 1 to 3 offline, then online, three times in a row | pass | pass |
| Fedora CoreOS 45 live: kexec into the same kernel | 4 CPUs, Ethernet, HDMI picture, serial console | 4 CPUs, Ethernet, HDMI picture, serial console |
| CPUs offline and online again after the kexec | pass | pass |
| Raspberry Pi OS (Linux 6.18 `rpi-2712`): 4 CPUs, CPUs 1 to 3 offline, then online, three times in a row | pass | not run |
| Raspberry Pi OS: fan, `vcgencmd get_throttled`, CPU clock | fan follows its cooling state (off at 30 °C, 2100 rpm when set to state 3), `0x0`, 2.4 GHz | not run |
| Restart from the OS (`systemctl reboot`) | pass, from Fedora CoreOS and from Raspberry Pi OS | not run |

Raspberry Pi 3B (1 GB), UEFI image, without the fix (2026-11-29; the Pi 3 UEFI port's prebuilt BL1 and FIP, TF-A v2.9): CPU 1 goes offline, `echo 1` leaves it offline with `CPU1: failed to come online`; `nproc` 4, then 1 after taking CPUs 1 to 3 offline, still 1 after putting them online again, under Raspberry Pi OS (Linux 6.18) and under Debian's Linux 7.3. With TF-A `lts-v2.14.15` and the patch (BL1 and FIP built by rpi-uefi-build):

| | UEFI |
|---|---|
| Raspberry Pi OS (Linux 6.18): CPUs 1 to 3 offline, then online, three times in a row | pass |
| Debian (Linux 7.3): CPUs 1 to 3 offline, then online, three times in a row | pass |
| Debian: kexec into the same kernel | 4 CPUs, Ethernet, KMS display driver, serial console; CPUs offline and online again after it |
| Ethernet, HDMI picture, serial console (both systems) | pass |
| Restart from the OS (`systemctl reboot`) | the reset works from both systems. After one of them the UEFI firmware stopped with an exception at its PXE start; it does that now and then after a warm restart with the prebuilt v2.9 too, so Trusted Firmware-A is not the cause |

Under U-Boot the Pi 3 has no Trusted Firmware-A (see [UPSTREAM.md](../UPSTREAM.md)).

Not tested with the fix: the Pi 500, Compute Module 5 and a D0 board.

## `0002-rpi4-keep-a-stdout-path-the-device-tree-already-has.patch`

Our own change; upstream does not have it (existing work and the plan to send it: [UPSTREAM-TRACKING.md](../UPSTREAM-TRACKING.md)).

On the Pi 4, BL31 rewrites the device tree it got from the firmware (PSCI node, reserved memory) and, since 2019, also sets `/chosen/stdout-path = "serial0"`. Raspberry Pi's tree already has that property, with the line speed: `serial0:115200n8`. Replacing it drops the speed, and a Linux kernel that takes its console from `stdout-path` then opens the serial port at its default of 9600 baud:

```
# stty -F /dev/ttyS0 speed
9600
```

A terminal at 115200 shows the firmware, BL31 and U-Boot, and then only unreadable bytes from Linux. With the patch BL31 sets the property only when the tree has none. The Pi 5 platform code never set it and is not changed.

With v2.16.0 (the patch applies, 36 lines further down): tested on a Pi 4 under U-Boot and UEFI, 2026-11-30.

Tested on a Raspberry Pi 4 (8 GB, Rev 1.5, 2026-11-29) with BL31 built from `lts-v2.14.15` and both patches of that time (the CPU_OFF fix and this one), serial terminal at 115200 baud, no `console=` argument:

| | U-Boot (console on the mini UART) | UEFI (console on the PL011) |
|---|---|---|
| Raspberry Pi OS (Linux 6.18 `rpi-v8`) on the firmware's tree, without the patch | `stdout-path = "serial0"`, port at 9600 baud, only NUL bytes after the kernel starts | `stdout-path = "serial0"`; readable all the same, the port stays at 115200 |
| Raspberry Pi OS on the firmware's tree, with the patch | `stdout-path = "serial0:115200n8"`, port at 115200, kernel messages and login prompt readable | `stdout-path = "serial0:115200n8"`, readable as before |
| CPUs 1 to 3 offline, then online, three times in a row (Raspberry Pi OS, with the patch) | pass | pass |
| Restart from the OS (with the patch) | pass | not run |
| Fedora CoreOS 45 live (Linux 7.2.11, upstream tree loaded by iPXE), with the patch | kernel messages and login prompt readable, as before | not run |

On the Pi 4's mini UART the Raspberry Pi kernel also needs `8250.nr_uarts=1` on its command line (the Pi firmware adds it when it starts the kernel itself); that is separate from this patch.

The Pi 5's BL31 is the same with and without the patch (two builds differ only in the build time). The Pi 3 platform does not build the changed file (`plat/rpi/rpi4/rpi4_setup.c`), so the patch does not change it either.
