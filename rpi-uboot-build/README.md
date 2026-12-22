# rpi-uboot-build

Builds [U-Boot](https://github.com/u-boot/u-boot) for Raspberry Pi 3, 4 and 5 and downloads the Raspberry Pi firmware files needed to network boot them. U-Boot brings up ethernet (including the Pi 3's USB-attached LAN9514), fetches the ARM64 iPXE binary over TFTP and starts it.

CI builds this directory ([build-rpi-uboot.yml](../.github/workflows/build-rpi-uboot.yml)) and publishes the result as the stage image `ghcr.io/vholck/pxe-builds/rpi-uboot` (see "Using the stage image"). Build it yourself only for a local or debug build, or to create a per-device override.

## Boot chain

```
Pi ROM → TFTP: bootcode.bin (Pi 3 only)
       → TFTP: start.elf + fixup.dat (Pi 3) / start4.elf + fixup4.dat (Pi 4)
       → TFTP: config.txt  ([pi3]/[pi4]/[pi5] section selects kernel=u-boot-<model>.bin, os_prefix=rpi/)
       → TFTP: rpi/<device tree>.dtb, rpi/u-boot-<model>.bin
       → U-Boot DHCP (PXEClient vendor class) → ProxyDHCP reply (e.g. dnsmasq) → serverip set
       → U-Boot bootcmd → TFTP: ipxe/snponly-arm64-rpi.efi  (path baked in at build time —
                          a ProxyDHCP server cannot deliver the filename to U-Boot,
                          so it cannot be supplied via DHCP)
       → iPXE → ipxe/boot.ipxe
```

The Pi bootloader looks in a `<serial>/` directory first and falls back to the TFTP root. Pi 5 has no `bootcode.bin` or `start*.elf`; its EEPROM loads `config.txt` and the kernel directly.

The iPXE binary and `ipxe/boot.ipxe` come from [ipxe-build](../ipxe-build/).

## Using the stage image

The image `ghcr.io/vholck/pxe-builds/rpi-uboot` holds the finished `tftp/` tree (see "Output layout") and a start script, `stage.sh`. Run it with the TFTP root of your TFTP server mounted at `/out`. It copies its files there and exits:

```bash
docker run --rm -v /srv/tftp:/out -e PUID=1000 -e PGID=1000 ghcr.io/vholck/pxe-builds/rpi-uboot:latest
```

In a compose deployment it is a one-shot service that the TFTP server waits for. At every start it:

- logs what it publishes: each component of `build-info/rpi-uboot/build.json` (see [Records](#records)), or the older per-model files `<model>.txt` of an image from before the records.
- copies each file under a temporary name and renames it, so a client never downloads a half-written file. `config.txt` and `tryboot.txt` go last: they point at `rpi/`, which has to be complete before a Pi reads them.
- gives what it wrote to the owner `PUID`:`PGID` (default `500`:`500`), file by file. These are the only variables it reads.
- writes the list of the files it published to `build-info/rpi-uboot/published-files`, and deletes only files on the list of the previous start that the new image no longer ships. Anything else in the TFTP root is left alone: a per-device `<serial>/` directory, other images' files, files you put there yourself.
- writes `build-info/rpi-uboot/settings.json` (see [Records](#records)).

### Records

The image writes the two [build and settings records](../README.md#build-and-settings-records) into `build-info/rpi-uboot/` of the TFTP root, beside the older per-model files `rpi3.txt`, `rpi4.txt` and `rpi5.txt`, which stay:

- `build.json` is written by the build and copied like every other published file (it is in the manifest). Its components, each with the models it is for in `for`:
  - `U-Boot`, once per model: the tag and commit built, when, the patches applied (`patches/` and `patches/<model>/`, named by their path below `patches/`), and as options each Kconfig option the build sets whose final value differs from the model's defconfig, and the build settings compiled into U-Boot's environment and version string as that model got them (`CONSOLE_MAIN`, `EFI_ARM64_RPI_FILE`, `UBOOT_PRE_DHCP_SLEEP`, `UBOOT_LOCAL_BOOT_ORDER` when set, `UBOOT_EFI_FDT`, `UBOOT_VERSION_SUFFIX`, `SOURCE_DATE_EPOCH` when given). Two models built alike are listed once.
  - `Trusted Firmware-A` for the Pi 4 and the Pi 5 when its `UBOOT_RPI<n>_ARMSTUB` is `tfa`: tag, commit, the patches of [tfa/patches](../tfa/patches/), and as options `RPI3_RUNTIME_UART=-1` on the Pi 4 and `SOURCE_DATE_EPOCH` when given.
  - `Raspberry Pi firmware`: the commit the boot files, device trees and overlays come from.
  - `Linux device trees`: the devicetree-rebasing tag and commit of `rpi/upstream/`; on the Pi 5 with the two files of [dts/](../dts/) it adds.
  
  Its settings are `UBOOT_RPI4_ARMSTUB` and `UBOOT_RPI5_ARMSTUB`, which take effect at every build run, with what `config.txt` got. Each model's components are saved with its build cache (`generic-<model>/record-components.json`, `record-tfa.json`) and joined when the tree is assembled, so a model that a local build skipped because it was already built is in the record too.
- `settings.json` is written by the container at every start and replaced at the next: `PUID` and `PGID` (default `500`). It is not shipped and not in the manifest, so the cleanup never deletes it. A failure to write it is logged and never stops the staging.

CI checks `build.json` with [check.sh](../build-info/check.sh), including that each model's `U-Boot` and `Trusted Firmware-A` list exactly the patch files of their directories.

## Output layout

```
out/
├── tftp/                      ← copy the contents of this directory to the TFTP root
│   ├── bootcode.bin           ← Pi 3 ROM requirement
│   ├── config.txt             ← shared by all models, see below
│   ├── tryboot.txt            ← a copy of config.txt
│   ├── start.elf, fixup.dat           (Pi 3)
│   ├── start4.elf, fixup4.dat         (Pi 4)
│   ├── rpi/                   ← loaded through os_prefix=rpi/ in config.txt
│   │   ├── u-boot-rpi3.bin, u-boot-rpi4.bin, u-boot-rpi5.bin
│   │   ├── bl31-rpi4.bin, bl31-rpi5.bin   ← Trusted Firmware-A, the armstub of the Pi 4 and Pi 5 (see below)
│   │   ├── bcm2710-*.dtb, bcm2711-*.dtb, bcm2712-*.dtb
│   │   ├── upstream/broadcom/ ← upstream Linux device trees, see dts/README.md
│   │   └── overlays/*.dtbo, README   ← the firmware uses rpi/overlays/ only if README exists
│   ├── build-info/rpi-uboot/  ← build.json (see Records); rpi3.txt, rpi4.txt, rpi5.txt: build info per model
│   └── {serial}/              ← optional per-device override (only when SERIAL is set)
├── generic-rpi3/              ← per-model build cache, not served; record-components.json, record-tfa.json: its part of build.json
├── generic-rpi4/
└── generic-rpi5/
```

### One tree for all models

Only the files the Pi bootloader and `start*.elf` insist on finding in the TFTP root stay there: `bootcode.bin`, `start*.elf`, `fixup*.dat` and `config.txt`. Everything loaded after `config.txt` has been read (U-Boot, the device tree, overlays) is in `rpi/`, selected with `os_prefix=rpi/`. A per-device `{serial}/` directory is self-contained and does not use `rpi/`.

Files that differ per model have model-specific names, so they can share one directory. The two that would collide, the U-Boot binary and `config.txt`, are handled like this:

- U-Boot is written as `rpi/u-boot-<model>.bin`.
- `config.txt` uses section filters. The firmware reads it top to bottom and applies a `[pi4]` section only on Pi 4 hardware (4B, 400, CM4), a `[pi3]` section only on Pi 3 hardware, and so on. `[all]` applies to every board again. As written with the default settings (`UBOOT_RPI4_ARMSTUB=tfa`, `UBOOT_RPI5_ARMSTUB=tfa`; with `firmware` the `armstub=` and `enable_gic=` lines of that model are left out, see [Trusted Firmware-A on the Pi 4 and Pi 5](#trusted-firmware-a-on-the-pi-4-and-pi-5)):

```
[pi3]
kernel=u-boot-rpi3.bin
uart_2ndstage=1
dtoverlay=miniuart-bt
dtoverlay=vc4-kms-v3d
[pi4]
kernel=u-boot-rpi4.bin
uart_2ndstage=1
dtoverlay=vc4-kms-v3d-pi4
armstub=bl31-rpi4.bin
enable_gic=1
[pi5]
kernel=u-boot-rpi5.bin
dtoverlay=vc4-kms-v3d-pi5
armstub=bl31-rpi5.bin
[all]
os_prefix=rpi/
arm_64bit=1
enable_uart=1
disable_overscan=1
```

`enable_uart=1` applies to every model. On a Pi 5 it needs `patches/0005`: without that patch U-Boot stops at its prompt and never boots (see `patches/README.md`). With `enable_uart=1` the Pi 5 also gets a U-Boot console on GPIO 14 and 15 (`patches/rpi5/0017`), like the Pi 3 and Pi 4. That console starts later than theirs, so U-Boot's first lines are printed there as a marked replay (`patches/rpi5/0019`); the banner itself goes to the debug connector only.

No model has a `framebuffer_swap` line. U-Boot draws in the firmware's default colour order, and `patches/0009` stops it from asking the firmware to flip that order, which is what used to swap red and blue on HDMI (a red netboot.xyz menu instead of a blue one). Until that patch the Pi 3 had `framebuffer_swap=0` to hide the flip; with the patch the line itself swaps the colours, so do not add it. See `patches/README.md`.

`dtoverlay=vc4-kms-v3d` on the Pi 3, `dtoverlay=vc4-kms-v3d-pi4` on the Pi 4 and `dtoverlay=vc4-kms-v3d-pi5` on the Pi 5: with the firmware's device tree, Raspberry Pi's kernel has no display driver without it, and on a Pi 3 it draws red and blue swapped on the firmware's framebuffer (see the `config.txt` section of [UPSTREAM.md](../UPSTREAM.md)).

Any Pi of a supported model boots from this tree without registering its serial or MAC anywhere. What each Pi boots after that is decided in iPXE (`ipxe/boot.ipxe`, see [ipxe-build](../ipxe-build/)).

### Per-device override

A `<serial>/` directory in the TFTP root takes precedence over the flat files for that one Pi. Use it when a single Pi needs different firmware settings or a different boot firmware (for example the UEFI firmware from [rpi-uefi-build](../rpi-uefi-build/)). Set `SERIAL` (with a single `MODEL`) to create `tftp/<serial>/`, or run `add-serial.sh` afterwards.

The serial is the last 8 hex digits of `grep Serial /proc/cpuinfo`, or read it from the TFTP server's log when the Pi requests `<serial>/start4.elf`.

## Trusted Firmware-A on the Pi 4 and Pi 5

A Pi runs a small firmware at the highest privilege level (EL3) in front of the kernel. On the Pi 4 and Pi 5 this build makes that upstream [Trusted Firmware-A](https://github.com/ARM-software/arm-trusted-firmware) (BL31), which gives Linux PSCI: the calls to stop and start CPUs. It is built from the release pinned by `RPI5_TFA_TAG` in [build.env](../build.env) with the patches in [tfa/patches](../tfa/), the same the Pi 4 and Pi 5 start with under UEFI ([rpi-uefi-build](../rpi-uefi-build/)). It is served as `rpi/bl31-rpi4.bin` and `rpi/bl31-rpi5.bin`, and the `[pi4]` and `[pi5]` sections of `config.txt` name it with `armstub=` (the firmware loads an armstub from the `os_prefix` directory, like the kernel); the Pi 4's section also states `enable_gic=1`, which its BL31 needs.

What it replaces:

- **Pi 4:** the firmware's built-in stub, which only parks the other CPUs for a "spin table" start and has no PSCI. Linux cannot take a CPU offline (there is no `online` file for CPUs 1 to 3) and refuses kexec: `Can't kexec: CPUs are stuck in the kernel.`
- **Pi 5:** the stub built into the bootloader, which has PSCI but cannot start a CPU again (below).
- **Pi 3:** not changed. It starts U-Boot through the firmware's spin table stub and has no PSCI under U-Boot; Trusted Firmware-A needs more there (a two-part image at fixed addresses) and is not built ([UPSTREAM.md](../UPSTREAM.md)).

**The device tree must say PSCI too.** Trusted Firmware-A rewrites the firmware's tree (`/psci` node, `enable-method = "psci"` on every CPU), and U-Boot hands that tree on. An operating system that loads the upstream Linux tree instead gets a tree that says `spin-table` on the Pi 4, and would start one CPU. U-Boot carries the firmware tree's start method (`/psci`, `enable-method`, Trusted Firmware-A's reserved memory, no spin-table `/memreserve/`) into every such tree it fixes up: `UBOOT_EFI_FDT=upstream`, a tree loaded from a disk (`booti`), and a tree an EFI loader passes through the Device Tree Fixup Protocol ([patch 0014](patches/README.md)). iPXE from [ipxe-build](../ipxe-build/) also copies `/psci` and `enable-method` into a tree loaded with `fdt` ([its patch 0001](../ipxe-build/patches/README.md)), which is what serves the UEFI firmware.

**Why on the Pi 5.** With the built-in stub, a CPU that Linux takes offline cannot be started again:

```
# echo 0 > /sys/devices/system/cpu/cpu3/online
# echo 1 > /sys/devices/system/cpu/cpu3/online
CPU3: failed to come online
```

and a kernel started with kexec runs on 1 of 4 CPUs, because kexec takes the other CPUs offline first. That affects kexec-based reboots and updates, kdump and installers that kexec. The stub is Raspberry Pi's own fork of Trusted Firmware-A; a fix is under review there (see [UPSTREAM-TRACKING.md](../UPSTREAM-TRACKING.md)). Upstream Trusted Firmware-A needs [patch `0008`](patches/README.md) in U-Boot to work.

**No runtime console on the Pi 4.** The Pi 4's Trusted Firmware-A is built with `RPI3_RUNTIME_UART=-1` (upstream's default there is `0`; the Pi 3 platform's is `-1`), here and in the UEFI image. Before a reset, Trusted Firmware-A waits until its runtime console has sent everything, with no time limit, and that console is the UART on GPIO 14/15 at boot. When the OS has given that UART to another device, the reset can wait forever: with `dtoverlay=miniuart-bt` (the UEFI image's setting) it is the PL011, which Linux on the upstream tree hands to the Bluetooth chip with RTS/CTS flow control. After a kexec the chip stops answering, and a restart then hung after `reboot: Restarting system` until the power was cut (Fedora CoreOS under UEFI, about one restart in five without a display connected). Trusted Firmware-A now prints nothing after the boot; its crash console still works. The Pi 5 keeps its runtime console: it is the debug UART, which the OS does not give to another device.

**Tested on a Pi 4** (8 GB, Rev 1.5, 2026-11-29) with this build, Fedora CoreOS 45 live (Linux 7.2.11) with the upstream tree loaded by iPXE `fdt`:

| | Built-in stub | Trusted Firmware-A |
|---|---|---|
| CPUs at boot | 4, `spin-table` | 4, `psci: PSCIv1.1 detected in firmware` |
| CPUs 1 to 3 offline, then online (three times) | not possible | pass |
| kexec into the same kernel | refused | 4 CPUs, Ethernet, HDMI picture, serial console; CPUs offline and online again |
| Serial console (`ttyS1`), HDMI, Ethernet with the board's MAC, USB storage | work | work |
| Memory of Trusted Firmware-A (first 512 KB) | - | reserved in Linux (`/proc/iomem`) |

Not tested on the Pi 4: Raspberry Pi OS and other kernels on the firmware's tree, the Pi 400 and Compute Module 4, power off and suspend.

**Tested on a Pi 5** (8 GB, 2026-11-28, before the patch in `tfa/patches` was added) with this build, after a power cycle and after a reboot:

| | Built-in stub | Trusted Firmware-A |
|---|---|---|
| Fedora CoreOS 45 (Linux 7.2.11): CPUs 1 to 3 offline, then online | fail | pass |
| Fedora CoreOS 45: kexec | 1 of 4 CPUs | 4 CPUs, Ethernet, HDMI |
| Raspberry Pi OS (Linux 6.18 `rpi-2712`): a CPU offline, then online | fail | pass |
| Raspberry Pi OS: fan, temperature, `vcgencmd get_throttled`, CPU clock | fan running, `0x0`, 2.4 GHz | fan running, `0x0`, 2.4 GHz |
| CPU speed (Fedora CoreOS, `openssl speed`), frequency scaling | baseline | the same |
| Serial console (GPIO), HDMI, Ethernet | work | work |
| Suspend states offered by Linux (`/sys/power/state`) | none (Raspberry Pi OS) | none (Raspberry Pi OS) |

With the patch in `tfa/patches` (2026-11-29, same board) the Trusted Firmware-A column holds: see the Pi 5 table in [tfa/README.md](../tfa/README.md) (CPUs offline and online three times, kexec with 4 CPUs, fan, restart from the OS).

Not tested: suspend to RAM (Raspberry Pi's stub has support for it that upstream lacks; neither system offered it here), the Pi 500 and Compute Module 5, a D0 board.

`UBOOT_RPI4_ARMSTUB=firmware` and `UBOOT_RPI5_ARMSTUB=firmware` build without it for that board: no `bl31-rpi<n>.bin`, no `armstub=` line. To try that on one Pi, give it a [per-device override](#per-device-override) whose `config.txt` has no `armstub=` line.

## U-Boot DHCP and serverip

U-Boot is built with these non-default options:

| Option | Purpose |
|--------|---------|
| `bootp_vci=PXEClient` (env) | Sends `PXEClient` as vendor class so a ProxyDHCP server (such as dnsmasq) replies |
| `CONFIG_DHCP_PXE_CLIENTARCH=0xb` | Client architecture 11 (ARM64 EFI), by which a DHCP server tells an arm64 EFI client apart. A dnsmasq ProxyDHCP server answers an EFI architecture that has one `pxe-service` entry with its own address only, which is all U-Boot takes from it; without the option dnsmasq does not answer as ProxyDHCP at all |
| `CONFIG_SERVERIP_FROM_PROXYDHCP` | Reads `serverip` from `siaddr` in the ProxyDHCP reply (U-Boot ignores option 66). When no ProxyDHCP server answers, the DHCP server's own `siaddr` is used ([patches/0004](patches/)) |
| `CONFIG_BOOTP_SEND_HOSTNAME` | Sends board hostname in DHCP requests for model identification in logs |
| `netboot` (env) | Runs dhcp to get serverip, then TFTP-fetches the EFI binary by a hardcoded filename and boots it with bootefi. With `UBOOT_EFI_FDT=upstream` (any Pi) it first fetches `rpi/upstream/${fdtfile}` (`efifdt`) and hands that device tree to bootefi; a board without one gets the firmware's tree |
| `localboot` (env) | Upstream's standard boot (`bootflow scan`, upstream's own `bootcmd`) of the local devices in upstream's `boot_targets`: `mmc` and `usb`, on the Pi 5 also `nvme`, or the list in `UBOOT_LOCAL_BOOT_ORDER`. The network targets `pxe` and `dhcp` are taken out of `boot_targets` for the scan and put back afterwards |
| `fdtvar` (env), `CONFIG_CMD_NVEDIT_EFI` | Publishes the UEFI variable `FdtFile` (vendor GUID `eedf58fc-1b9b-4ab0-8b6b-954d79d6b052`, boot services only): the path of the board's upstream Linux device tree in the layout distributions use, U-Boot's own `${fdtfile}` (e.g. `broadcom/bcm2711-rpi-4-b.dtb`). A loader reads it to load the tree an OS needs; iPXE: `fdt <OS tree folder>/${efi/FdtFile:string}`. U-Boot still hands over the firmware's tree. Run first by `bootcmd`, so it is there for network and local boots |
| `bootcmd` (env) | Runs `fdtvar`, then `netboot`. If a step fails (server down, link not up yet) or iPXE returns (netboot.xyz's "Boot from local hdd" is iPXE returning), it runs `localboot`, so an SD card, USB drive or NVMe drive with an OS boots. If nothing boots, it waits 10 seconds and resets, so a headless Pi keeps retrying instead of stopping at the U-Boot prompt. Ctrl-C during the wait gives the prompt |
| Pi 5 patches | Upstream U-Boot has no Ethernet on the Pi 5. [patches/rpi5/](patches/rpi5/) adds it; see [patches/README.md](patches/README.md) |
| Version string | The banner reads `U-Boot <version>-pxe-<commit>` for CI builds and `<version>-pxe` for local ones (`UBOOT_VERSION_SUFFIX`), instead of `-dirty`. The date after it is the commit's in CI builds and the build's in local ones (`SOURCE_DATE_EPOCH`) |
| USB (`CMD_USB`, `USB_XHCI_*`, `USB_KEYBOARD`) | A USB keyboard works in iPXE. USB is started by the preboot command of each defconfig (`usb start`), not by the boot commands |
| GENET patch | [patches/0001-bcmgenet-clear-ID_MODE_DIS-for-rgmii-rxid.patch](patches/); background in [GENET-TX-FIX.md](GENET-TX-FIX.md) |

## Configuration

Build settings are in [build.env](../build.env) at the repository root, the file CI builds with; a local build reads it with `--env-file ../build.env`. `MODEL`, `SERIAL`, `FORCE_UBOOT_REBUILD`, `UBOOT_DEBUG_ARTIFACTS` and `OUT_DIR` are for local builds only: give them on the command line. The build settings have no default anywhere else: a build that is not given one stops and names it. The Value column says where the value comes from.

| Variable | Description | Value |
|----------|-------------|---------|
| `MODEL` | Target Pi model(s): `rpi3`, `rpi4`, `rpi5`, or a space-separated list. Must be a single model when `SERIAL` is set | all three |
| `SERIAL` | Optional. Creates the per-device override `tftp/<serial>/` | *(empty)* |
| `UBOOT_TAG`, `UBOOT_COMMIT` | U-Boot release to build and the commit the tag must point to; the image build fails when it does not | [build.env](../build.env) |
| `RPI_FIRMWARE_REF` | raspberrypi/firmware commit the boot files come from; the same setting for rpi-uefi-build | [build.env](../build.env) |
| `UBOOT_PRE_DHCP_SLEEP` | Seconds U-Boot waits before DHCP, for all models. Empty keeps the per-model default in `build.sh`. U-Boot waits for the link and retries DHCP by itself, so a wait is not needed for a working network | [build.env](../build.env) |
| `UBOOT_LOCAL_BOOT_ORDER` | Local devices `localboot` tries, in this order: any of `mmc` (SD card), `usb` and `nvme` (Pi 5 only; left out on the Pi 3 and Pi 4), space-separated, e.g. `usb mmc`. Empty keeps upstream's order (`mmc usb`, on the Pi 5 `mmc nvme usb`). Also used by CI | [build.env](../build.env) |
| `UBOOT_EFI_FDT` | Every Pi: device tree U-Boot hands to iPXE and from there to the kernel it starts ([rules R3 and R4](../README.md#design-rules)). `firmware` (the default) = the firmware's tree, Raspberry Pi's; an OS that needs the upstream tree loads it itself by the `FdtFile` variable (for example `fcos.ipxe` from [coreos-build](../coreos-build/)), so every OS boots; the overlays in `config.txt` (`vc4-kms-v3d`, `-pi4`, `-pi5`) give Raspberry Pi's kernel its display. `upstream` = the board's upstream Linux tree, `rpi/upstream/<fdtfile>` (built from devicetree-rebasing at `RPI_DT_TAG` in `build.env`; the Pi 5's with the RP1's GPIO UART, Wi-Fi MAC slot and fan added, see [dts/README.md](../dts/README.md)), for OS boots that cannot load a tree themselves (netboot.xyz entries); on a Pi 5 distribution kernels need it for Ethernet and USB behind RP1. U-Boot applies its own fixups to it as to the firmware's (memory, MAC address, `stdout-path` by `CONSOLE_MAIN` with patch `0007`, on the Pi 5 the GPIO UART with patch `rpi5/0021`), and on a Pi 4 behind Trusted Firmware-A it copies the PSCI start method and BL31's reserved memory from the firmware's tree (patch `0014`; the upstream Pi 3 and Pi 4 trees say `spin-table`, which only the firmware's own stub serves, and Linux otherwise starts one CPU); on every Pi it copies the firmware's board facts that Raspberry Pi's kernel and tools read, `/system` (revision code and serial number: the `Revision` line of `/proc/cpuinfo`, `rpi-eeprom-update`) and `/chosen/bootloader` (patches `0015` and `0013`), but not the firmware's other `/chosen` properties (`rpi-boardrev-ext`, `rpi-min-boot-ver`, `rpi-serial64`, ...); the overlays of `config.txt` reach only the firmware's tree, which U-Boot keeps for itself. Boards without an upstream tree (CM3, CM4, CM5, Pi 500) get the firmware's. Every OS started through iPXE then gets the upstream tree. **Raspberry Pi's kernel (Raspberry Pi OS) on the upstream tree, per family**: Pi 5, does not start (measured under UEFI with the same tree, rpi-uefi-build's `UEFI_DT=upstream`: kernel and initramfs loaded, then nothing on serial, display or network, 2026-12-18; not measured under U-Boot); Pi 4, starts (under U-Boot with patches `0013` to `0015`, 2026-12-21: 4 CPUs, no failed unit, `rpi-eeprom-update` works; under UEFI 2026-12-20); Pi 3, not yet measured. Fedora CoreOS and Debian 13 boot on both trees (with this setting under U-Boot measured on the Pi 4). Keep `firmware` on a Pi 5 that also boots Raspberry Pi OS, and on a Pi 3 until it is measured. Local boot (`localboot`) is not affected. Replaced `UBOOT_RPI5_EFI_FDT` (Pi 5 only, same values and default) in 2026-12; a build given the old name stops and names the new one. Also used by CI | [build.env](../build.env) |
| `UBOOT_RPI4_ARMSTUB`, `UBOOT_RPI5_ARMSTUB` | EL3 firmware (PSCI) of a Pi 4 and of a Pi 5: `tfa` = Trusted Firmware-A built from `RPI5_TFA_TAG` with the patches in `tfa/patches` and named in `config.txt` as `armstub=`; `firmware` = the firmware's built-in stub (upstream behaviour). See [Trusted Firmware-A on the Pi 4 and Pi 5](#trusted-firmware-a-on-the-pi-4-and-pi-5). Also used by CI | [build.env](../build.env) |
| `CONSOLE_MAIN` | Main console of the operating system, one setting for every Pi and both firmwares ([rule R2](../README.md#design-rules)): `auto` = the display when one is connected, else serial; `serial` = serial also with a display (the display gets output too). U-Boot gets it as the environment variable `console_main` (patch `0007`); for one boot it can be changed at the U-Boot prompt | [build.env](../build.env) |
| `RPI5_FAN`, `RPI5_FAN_START_TEMP`, `RPI5_FAN_MAX_TEMP`, `RPI5_FAN_OS_PERCENT` | Fan of a Pi 5 or CM5, one setting for both firmwares (patch `rpi5/0022`). The Raspberry Pi bootloader stops the fan before U-Boot starts. `ramp` = U-Boot sets the speed from the SoC temperature for as long as it or an EFI program (iPXE, a boot menu) runs: off below the start temperature, 30 % there, rising to full speed at the max temperature, off again 5 degrees below the start; when an operating system is started the fan is left at `RPI5_FAN_OS_PERCENT` (100 = full speed, 0 = stopped), and a fan driver takes it over: Raspberry Pi OS, and a kernel with the RP1 PWM driver (Fedora CoreOS) on the upstream trees built here, which describe the fan ([dts/README.md](../dts/README.md#rpi5-fandtsi-the-fan-by-temperature)); under a kernel without one (Debian's) or a tree without the fan it keeps that speed whatever the temperature. `on` = full speed from the start of U-Boot. `firmware` = left as the bootloader set it (upstream behaviour): no fan until an operating system drives it. The temperatures are whole degrees C. The other Pi models have no such setting: they have no fan connector the board controls (a fan there runs from the 5 V pin, or from a GPIO pin or a HAT of the user's choice). | [build.env](../build.env) |
| `EFI_ARM64_RPI_FILE` | EFI binary path (relative to the TFTP root) baked into U-Boot bootcmd — must match the path the [ipxe-build](../ipxe-build/) image publishes. Also used by CI | [build.env](../build.env) |
| `FORCE_UBOOT_REBUILD` | `1` rebuilds and re-downloads everything for the selected models, even when none of the build's inputs changed (see below) | `0` |
| `UBOOT_DEBUG_ARTIFACTS` | `1` copies the U-Boot ELF, map and `.config` to `out/debug/` | `0` |
| `SOURCE_DATE_EPOCH` | Optional, from the shell, not in build.env: the time compiled into U-Boot and Trusted Firmware-A, in seconds since 1970, in place of the time of the build ([README of the repository](../README.md#building)). CI passes the time of the commit | *(not set: the current time)* |
| `OUT_DIR` | Host path to write output files into | `./out` |

## Usage

```bash
cd rpi-uboot-build

# Build all models; output in $OUT_DIR/tftp
docker compose --env-file ../build.env run --rm rpi-uboot-build

# One model only
MODEL=rpi4 docker compose --env-file ../build.env run --rm rpi-uboot-build

# Per-device override for one Pi (no rebuild if the model is already built from the same inputs)
MODEL=rpi4 SERIAL=12345678 docker compose --env-file ../build.env run --rm rpi-uboot-build
bash add-serial.sh rpi4 9abcdef0 "$OUT_DIR"      # more Pis of the same model

# Force a full rebuild
MODEL=rpi4 FORCE_UBOOT_REBUILD=1 docker compose --env-file ../build.env run --rm rpi-uboot-build
```

A local build keeps each model's result in `generic-<model>/` and reuses it only when nothing that went into it has changed: `build.sh` itself, `record.sh`, the patches of `patches/` and `patches/<model>/`, the settings it compiles in or uses (`CONSOLE_MAIN`, `RPI5_FAN*`, `UBOOT_PRE_DHCP_SLEEP`, `UBOOT_LOCAL_BOOT_ORDER`, `UBOOT_EFI_FDT`, `EFI_ARM64_RPI_FILE`, `UBOOT_VERSION_SUFFIX`, `UBOOT_DEBUG_ARTIFACTS`, `RPI_FIRMWARE_REF`), `SOURCE_DATE_EPOCH`, the U-Boot and devicetree-rebasing commits in the image, the files of [dts/](../dts/) and the compiler. A hash of all of them is kept in `generic-<model>/uboot-fingerprint`; when it differs the model is built again from scratch, so a changed setting or patch is never tested with an old binary. A build is only treated as complete once `u-boot.bin`, the `<model>.txt` build-info file and `record-components.json` (the model's part of `build.json`) all exist in `generic-<model>/`, so a run that failed halfway is redone on the next start. Trusted Firmware-A is rebuilt when its release, its patches, its flags or `SOURCE_DATE_EPOCH` change, or its `record-tfa.json` is missing; `UBOOT_RPI4_ARMSTUB` and `UBOOT_RPI5_ARMSTUB` and `config.txt` take effect at every run. A model built before the records and not built in the current run is named in a warning, and its components are missing from `build.json` until it is rebuilt.
