# Trusted Firmware-A patches

Source patches for [Trusted Firmware-A](https://github.com/ARM-software/arm-trusted-firmware) (TF-A), applied to the release pinned by `RPI5_TFA_TAG` in [build.env](../build.env) wherever this repository builds it:

- [rpi-uboot-build](../rpi-uboot-build/): BL31 as the `armstub=` of a Pi 4 and a Pi 5 started through U-Boot;
- [rpi-uefi-build](../rpi-uefi-build/): BL31 as the first stage of the Pi 4 and Pi 5 UEFI images (the Pi 5 image also gets the patches in `rpi-uefi-build/patches/rpi5-tfa`).

Both images take this directory as the named build context `tfa` (`docker build --build-context tfa=tfa ...`). A patch that no longer applies fails the build: when the pinned release contains it, remove the file.

Patches here are upstream commits that the pinned release lacks, kept as upstream wrote them (`git format-patch` output, named after the commit subject). Existing work and when each can go: [UPSTREAM-TRACKING.md](../UPSTREAM-TRACKING.md). Why each one exists: [UPSTREAM.md](../UPSTREAM.md).

## `0001-fix-rpi-re-enter-the-holding-pen-in-software-on-cpu-off.patch`

Upstream commit [`e290b85b6ffd`](https://github.com/ARM-software/arm-trusted-firmware/commit/e290b85b6ffd9af10b1e0df606cb2516109384aa) (in v2.16.0, not in the `lts-v2.14` line), unchanged.

Without it, a CPU that Linux stops through PSCI (`CPU_OFF`) on a Raspberry Pi 4 never starts again: TF-A asks for a warm reset of the core, which the Pi 4's SoC does not perform, so the core sleeps for good while `CPU_ON` reports success.

```
# echo 0 > /sys/devices/system/cpu/cpu1/online
psci: CPU1 killed (polled 0 ms)
# echo 1 > /sys/devices/system/cpu/cpu1/online
CPU1: failed to come online
CPU1: failed in unknown state : 0x0
```

kexec takes the secondary CPUs offline before it starts the new kernel, so that kernel ran on one CPU. The patch sends the stopped core back into TF-A's waiting loop in software. The code is shared by the Pi 3, Pi 4 and Pi 5 platforms, so the Pi 5 gets it too: there the warm reset worked, and with the patch it is no longer used.

Tested on a Raspberry Pi 4 (8 GB, Rev 1.5, 2026-11-29), Fedora CoreOS 45 live (Linux 7.2.11), TF-A `lts-v2.14.15` with this patch, both as the armstub in front of U-Boot and inside the UEFI image:

| | U-Boot | UEFI |
|---|---|---|
| CPUs 1 to 3 offline, then online, three times in a row | pass | pass |
| kexec into the same kernel | 4 CPUs, Ethernet, HDMI, serial console | 4 CPUs, Ethernet, HDMI, serial console |
| CPUs offline and online again after the kexec | pass | pass |

Without the patch (the Pi 4 UEFI port's prebuilt TF-A v2.9, which has the same code): offline works, online fails as shown above.

Tested on a Raspberry Pi 5 (8 GB, 2026-11-29) with the same builds, where the patch replaces a warm reset that worked:

| | U-Boot | UEFI |
|---|---|---|
| Fedora CoreOS 45 live: 4 CPUs, CPUs 1 to 3 offline, then online, three times in a row | pass | pass |
| Fedora CoreOS 45 live: kexec into the same kernel | 4 CPUs, Ethernet, HDMI picture, serial console | 4 CPUs, Ethernet, HDMI picture, serial console |
| CPUs offline and online again after the kexec | pass | pass |
| Raspberry Pi OS (Linux 6.18 `rpi-2712`): 4 CPUs, CPUs 1 to 3 offline, then online, three times in a row | pass | not run |
| Raspberry Pi OS: fan, `vcgencmd get_throttled`, CPU clock | fan follows its cooling state (off at 30 °C, 2100 rpm when set to state 3), `0x0`, 2.4 GHz | not run |
| Restart from the OS (`systemctl reboot`) | pass, from Fedora CoreOS and from Raspberry Pi OS | not run |

Not tested with the patch: the Pi 3 (its UEFI image keeps the port's prebuilt BL1 and FIP), the Pi 500, Compute Module 5 and a D0 board.
