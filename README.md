# pxe-builds

Ready-made network boot files for x86 PCs and Raspberry Pi 3, 4 and 5, built from pinned upstream sources with the fixes they need, and shipped as container images:

- **iPXE** for x86 BIOS, x86-64 UEFI and arm64 UEFI, with the netboot.xyz menu working on arm64 as well as x86.
- **U-Boot** and **EDK2 UEFI firmware** for the Raspberry Pi 3, 4 and 5 that boot over the network out of the box, including the Pi 5's Ethernet, which upstream U-Boot and the Pi 5 UEFI port do not drive.
- **Upstream Linux device trees** for the Pis, with the GPIO serial port upstream lacks on the Pi 5.
- **Fedora CoreOS** network boot scripts, including the extra initrd a Pi 5 needs to find its network.
- **NFS** (nfs-ganesha) and **iSCSI** (tgt) servers in user space, for diskless machines and network disks, and an **SMB** server (Samba) for installation media.
- **Proxmox VE network installation**: the official installer prepared for iPXE, and an answer server that picks each machine's answer file by MAC address.
- **Debian 13 root file systems** for diskless machines (arm64 for the Pis, amd64 for PCs), built weekly and published as release assets, with a stage image that puts a pinned version on the NFS server.

Every image is built in GitHub Actions from this repository. Nothing has to be compiled on the machine that serves the files: a TFTP server (dnsmasq, for example) only needs the files copied into its root, and the "stage" images do exactly that when they start.

## Images

All images are public: `ghcr.io/vholck/pxe-builds/<name>`, tagged with the commit they were built from and `latest` (CoreOS: a hash of its content).

| Image | Built from | What it does when it runs |
|---|---|---|
| `ipxe-build` | [ipxe-build/](ipxe-build/) | Copies the iPXE binaries and boot scripts into the TFTP root (`ipxe/`) and renders a `dnsmasq.conf` for ProxyDHCP into `/config` |
| `rpi-uboot` | [rpi-uboot-build/](rpi-uboot-build/), [dts/](dts/) | Copies the Raspberry Pi boot files, one shared `config.txt` and U-Boot for Pi 3, 4 and 5 into the TFTP root; every Pi boots it without per-board setup |
| `rpi-uefi` | [rpi-uefi-build/](rpi-uefi-build/), [dts/](dts/) | Creates a `<serial>/` directory with the UEFI firmware for each Pi listed in `RPI3_UEFI_SERIALS`, `RPI4_UEFI_SERIALS`, `RPI5_UEFI_SERIALS`; those Pis boot UEFI instead of U-Boot |
| `coreos` | [coreos-build/](coreos-build/) | Copies the Fedora CoreOS boot scripts and the Pi 5 extra initrds for the last six stable releases; rebuilt daily. Optional mirror mode: keeps the newest release's live files on the boot server |
| `nfs` | [nfs-build/](nfs-build/) | Runs nfs-ganesha for root file systems on NFS, with a helper for per-machine copies |
| `iscsi` | [iscsi-build/](iscsi-build/) | Runs tgt with one target per disk image, with a helper to make, copy and reset disks |
| `smb` | [smb-build/](smb-build/) | Runs Samba with one read-only share for installation media, for Windows Setup started from Windows PE over the network |
| `proxmox` | [proxmox-build/](proxmox-build/) | Stage mode: downloads a pinned Proxmox VE ISO, checks it and prepares kernel, initrd and ISO for network boot with your answer URL (into an HTTP server's directory). Answer mode: answers the automated installer with the answer file for that machine's MAC address |
| `ui` | [ui-build/](ui-build/) | Optional: web pages and a JSON API that show the deployment: the machines that boot from it and how far each boot got, what decides each machine's boot, NFS roots, iSCSI disks, deployed versions. Reads the data directories and the logs of dnsmasq and Matchbox, writes only its own data; no Docker socket |
| `roots-stage` | [roots-build/](roots-build/) | Downloads one pinned root file system (`debian-arm64`, `debian-amd64`: release assets `root-<name>-<tag>`, built weekly), checks it and unpacks it as `ro/<name>@<tag>` into the NFS server's directory, then points `ro/<name>@current` at it |
| `roots-local` | [roots-build/](roots-build/#local-build-image) | Builds, on your own host, root file systems that may be changed for your own use but not passed on, from the distributor's own download, into the same `ro/` layout; registers CPU emulation only when the host has none, and holds the build to half of the host's CPUs and memory by default. Privileged. Recipes: `raspios` (Raspberry Pi OS Lite 64-bit), `ubuntu-rpi` (Ubuntu Server for the Pi), `ubuntu` (Ubuntu Server, amd64) |

A stage image deletes only the files listed in its own manifest (`build-info/<image>/published-files`), so files you add to the TFTP root stay: a script `ipxe/hosts/<mac>.ipxe` for one machine, Ignition configs in `coreos/ignition/`, a hand-made `<serial>/` directory for one Pi. `build-info/` also records exactly what was built: source commits, patches, settings (see [Build and settings records](#build-and-settings-records)). Two names are the iPXE stage's own although no manifest lists them, because it writes them itself at every start: `ipxe/matchbox.ipxe` and `ipxe/menu.ipxe`. It replaces them, and removes them when `MATCHBOX_ENABLED` is not 1 or `UI_MENU=0`; do not keep a file of your own under either name.

## What is added, fixed or changed

The full list, with the reason and the evidence for each item, is [UPSTREAM.md](UPSTREAM.md). In short:

**iPXE** ([details](UPSTREAM.md#ipxe-ipxe-build))
- Pinned to an iPXE master commit with the TLS 1.3 fixes that the last release (v2.0.0) lacks; HTTPS downloads from Flatcar, Alpine, Debian and NixOS servers work.
- netboot.xyz works on arm64: iPXE reports netboot.xyz's version so the menu does not replace it with its own x86 binary, and it trusts the netboot.xyz CA so the menu's signature checks pass.
- BIOS clients get `ipxe.kpxe` (iPXE's own network drivers, the card's PXE ROM as fallback) instead of `undionly.kpxe`: 13 to 23 times faster downloads in tests. Cards whose driver fails can be listed for `undionly.kpxe`.
- Fixes (patches): a device tree loaded with `fdt` keeps the board's MAC address and console; it is passed through U-Boot's device tree fixups; NFS downloads no longer fail when the portmapper answers late; the UEFI builds no longer freeze under U-Boot (they do not halt the CPU there), so one arm64 build serves UEFI firmware and U-Boot.
- HTTPS, NFS, FTP, `imgverify`, NTP and debugging commands compiled in; IPv4 only by default (saves about 4 s per boot without an IPv6 router).

**U-Boot for the Pis** ([details](UPSTREAM.md#u-boot-rpi-uboot-build))
- Pi 5: Ethernet and USB through the RP1 chip (patch series from siderolabs/sbc-raspberrypi, rebased), PHY and link fixes, a console on the GPIO header (pins 14/15, like the Pi 3 and Pi 4) with a replay of the early boot messages.
- Pi 4: Ethernet after a firmware netboot (on the tested board no frame reached the wire at 1 Gbit/s, so DHCP never got an answer); 3 s faster start, because the SD controller of the WiFi chip is not scanned.
- Network first: DHCP, then iPXE; if that fails or iPXE returns, the local disks (SD, USB, NVMe); if nothing boots, a reset after 10 s, so a headless Pi keeps trying.
- Works with a ProxyDHCP server as well as with a single DHCP server that names the boot server.
- Fixes for upstream bugs: a pointer corruption at start (crashed iPXE on the Pi 5), stray break characters stopping the boot, warnings on empty SD slots.
- Publishes the UEFI variable `FdtFile` with the board's upstream device tree name ([rule R3](#design-rules)); the OS console follows `CONSOLE_MAIN` ([rule R2](#design-rules)).
- Pi 5: the fan follows the SoC temperature while U-Boot, iPXE or a boot menu runs (`RPI5_FAN`); the Raspberry Pi bootloader stops it, and without this a board waiting at a menu reached 67 °C.

**UEFI firmware for the Pis** ([details](UPSTREAM.md#edk2-uefi-firmware-rpi-uefi-build))
- Network boot on the Pi 3 (iPXE's USB Ethernet driver inside the firmware) and the Pi 5 (a new driver for the RP1 Ethernet; about 30 MB/s after a receive ring fix).
- Pi 3, Pi 4 and Pi 5: Trusted Firmware-A built from a pinned upstream release (`RPI5_TFA_TAG` in [build.env](build.env); one with the CVE-2025-10263 workaround for the Pi 5 and the fix that lets a Pi 3 or Pi 4 restart a stopped CPU) instead of the ports' older copies, so CPU hotplug and kexec work.
- Pi 5: console and diagnostics on the GPIO header.
- Headless behaviour: reset when nothing boots, PXE before local disks before HTTP boot, no IPv6 boot options waiting minutes for a router.
- Pi 4: the device tree is now found (the address in `config.txt` pointed inside the firmware image).
- ACPI plus device tree by default, so Raspberry Pi kernels boot as well as distribution kernels; `FdtFile`, `CONSOLE_MAIN` and the Pi 5's fan (`RPI5_FAN`) as under U-Boot.

**Device trees** ([dts/](dts/README.md)): the Pis' trees from upstream Linux (devicetree-rebasing, pinned to a Linux release), with an RP1 UART node on the Pi 5 so Linux can use the GPIO serial port.

**Fedora CoreOS** ([details](UPSTREAM.md#fedora-coreos-coreos-stage)): Fedora's unmodified live PXE files, plus an extra initrd with `rp1_pci` for the Pi 5, and the Ignition config handed over in an initrd because Ignition does not retry a TFTP download.

**NFS and iSCSI** ([nfs-ganesha](UPSTREAM.md#nfs-ganesha-nfs-service), [tgt](UPSTREAM.md#tgt-iscsi-service)): Debian's packages with settings for network roots: Ganesha 9.14 so Linux 6.19+ clients can use NFSv4, built here with patches against a race that hangs programs on NFSv4 roots and against two security faults, TCP only, no caches that hide changes made on the server; one iSCSI target per disk with stable serial numbers, thin provisioning and dead-connection detection. No kernel modules on the host, no `--privileged`.

What exists upstream for each change, and when it can be dropped, is tracked in [UPSTREAM-TRACKING.md](UPSTREAM-TRACKING.md). A daily [upstream watch](.github/workflows/upstream-watch.yml) reports new patch series, pull requests and releases that touch them to [issue #1](https://github.com/vholck/pxe-builds/issues/1).

## Build and settings records

Each image records two things about itself, as two small JSON files in `build-info/<image>/` at the top of the directory it writes to (the TFTP root for the stage images, the data directory for a service):

| File | Written | Says |
|---|---|---|
| `build.json` | when the image is built; never changed after | every source built into or shipped by the image, with its version, exact commit, the patches applied and the build options that differ from upstream; the commit and CI run of this repository that built it; the build settings from [build.env](build.env) |
| `settings.json` | each time the container starts | the settings the container runs with, each beside the image's own default |

The [ui](ui-build/) shows them on its Deployed page; on the host, `jq . build-info/<image>/build.json` does the same. Every image writes them. The iPXE and Raspberry Pi firmware images still write their older files (one fact per file, or `key=value` lines) into the same directory as well.

```json
{
  "format": 1,
  "image": "rpi-uboot",
  "built_by": {
    "repository": "https://github.com/vholck/pxe-builds",
    "commit": "<commit of this repository>",
    "run": "https://github.com/vholck/pxe-builds/actions/runs/<id>"
  },
  "components": [
    { "name": "U-Boot", "for": ["rpi3", "rpi4"],
      "source": "https://github.com/u-boot/u-boot",
      "version": "v2026.10", "commit": "<40 hex digits>",
      "built": "2026-12-03T08:02:01Z",
      "patches": ["0001-example.patch", "0002-example.patch"],
      "options": [{ "name": "CONFIG_EXAMPLE", "value": "y" }] },
    { "name": "Raspberry Pi firmware", "for": ["rpi3", "rpi4", "rpi5"],
      "source": "https://github.com/raspberrypi/firmware",
      "commit": "<40 hex digits>",
      "patches": [], "options": [] }
  ],
  "settings": [
    { "name": "CONSOLE_MAIN", "value": "serial", "default": "serial" }
  ]
}
```

```json
{
  "format": 1,
  "image": "rpi-uefi",
  "started": "2026-12-05T21:02:11Z",
  "settings": [
    { "name": "RPI4_UEFI_SERIALS", "value": "1234abcd", "default": "", "effect": "1 Pi 4 boots UEFI" },
    { "name": "PUID", "value": "500", "default": "500" },
    { "name": "SMB_PASSWORD", "secret": true, "set": true }
  ]
}
```

| Field | Meaning | Rule |
|---|---|---|
| `format` | version of this format, now `1` | a reader ignores fields it does not know, and shows the file as written when it does not know the number |
| `image` | the image's name, as in `build-info/<image>/` | |
| `built_by` | repository, commit and CI run that built the image | a build by hand has `"run": "by hand"`; a repository or commit that was not passed to the build is `"unknown"` |
| `components[]` | each source built into or shipped by the image | a flat list. A source that is built differently per Pi model is listed once per difference, with the models in `for`; an image that is not per model leaves `for` out. The same version of a component appears once per model; an image that carries several releases of one source lists each. The list may be empty |
| `version`, `commit` | the upstream tag or release, and the exact commit | at least one of them. `commit` is the full id of what was checked out, read from the source at build time, not copied from a setting. A component that is a distribution package has `version` only |
| `built` | when the component was built (UTC, `2026-01-31T12:00:00Z`) | optional |
| `patches[]` | the patches applied, in the order applied, each named by its path below the image's `patches/` directory | always present; an empty list means none. Written by the loop that applies the patches |
| `options[]` | build options that differ from the upstream default (`name`, `value`) | always present; an empty list means none |
| `settings[]` in `build.json` | the build settings the image was built with | optional; a fixed list per image, never the whole environment |
| `started` | when the container wrote `settings.json` (UTC) | |
| `settings[]` in `settings.json` | the run-time settings in effect, after the image's own defaults and checks | a fixed list per image, never the whole environment; the list may be empty |
| `value`, `default` | what the setting is, and the image's own default | both are strings and both are always present (an empty string is a value). A deployment usually passes every variable, so "not set" cannot be told from "set to the default"; the two side by side is what can be known. A build setting in `build.json` has no default of the image's own ([build.env](build.env) is its only source), so its `default` is the value it was built with |
| `effect` | one short sentence on what the value leads to | optional; for a value that does not say it by itself (a client list after a default was applied, an option that is ignored) |
| `secret`, `set` | a setting whose value must not be shown: `"secret": true` and `"set": true` or `false` | a secret has no `value` and no `default`. Its value is written nowhere |

Scripts write the records with the functions of [build-info/record.sh](build-info/record.sh) (plain `sh` and `jq`), and [build-info/check.sh](build-info/check.sh) checks a record against the rules above, including that the recorded patches are the patch files in the repository; see [build-info/README.md](build-info/README.md). A component's `name`, `version` and `patches` are named as in [CycloneDX](https://cyclonedx.org/) (which has the commit under `pedigree.commits`), so that an SBOM can be made from `build.json` when something needs one.

## Using the images

[examples/compose/](examples/compose/) is a complete deployment: dnsmasq as ProxyDHCP and TFTP server next to your router's DHCP, fed by the stage images, with optional Matchbox, NFS, iSCSI and web pages that show it all (`ui`). Copy it, fill in `.env` from `.env.example`, and run `docker compose up -d`.

The boot flow it gives:

```
PC firmware (BIOS/UEFI) ─┐                      ┌─ ipxe/hosts/<mac>.ipxe  (one machine)
Pi boot ROM → U-Boot ────┼─→ iPXE → boot.ipxe ──┼─ Matchbox profile       (optional)
Pi boot ROM → UEFI ──────┘                      ├─ boot menu of the ui    (when it has a system to offer the machine)
                                                └─ IPXE_CHAIN_URI         (default: netboot.xyz menu)
```

The run-time settings of each image (variables, mounts) are in its README. Which Pis boot UEFI, what each machine boots and the network addresses are run-time choices; nothing about a particular board is compiled into any image.

### Switch ports of the machines that boot

On a switch that runs spanning tree, set the port of every machine that network-boots as an **edge port** (PortFast on Cisco, "edge" in the port's spanning-tree setting on UniFi and others). A port that is not an edge port may hold back traffic for up to 30 s each time its link comes up (listening and learning, twice the forwarding delay of 15 s), and the link comes up anew at every boot stage: boot ROM, second-stage loader, U-Boot or UEFI, iPXE, the OS. Firmware asks for an address only a few times, so the boot stops there or goes on much later. This holds for every platform; it shows most on a Pi 3, whose second-stage loader (`bootcode.bin`) gives up after five to seven tries of 5 s.

How it looks: the machine's DHCP requests reach the DHCP server and the server answers (the switch's own software may pass DHCP on while the port is still closed), but the machine keeps asking; it works on some boots and not on others; a Pi 3 hangs after `bootcode.bin` or reaches the menu 30 s late. With the port set as edge, the same Pi 3 went from 4 failed boots in 7 to none in 10, and each later stage got its address about 3 s sooner.

### Bootloader setting of a Pi 4 or Pi 5: the network install screen

A Pi 4 or Pi 5 keeps a few settings of its own in the bootloader EEPROM on the board. Raspberry Pi's default bootloader images set `NET_INSTALL_AT_POWER_ON=1`: at every power-on the boot ROM shows its network install screen ("Configure this Raspberry Pi", with a QR code) before it goes on to boot. That time passes before any file of these images is fetched, so nothing here can shorten it.

Measured on a Pi 5 (bootloader of 2026-10-30, boot order SD card then network, no SD card in it), power-on to the iPXE menu under U-Boot:

| `NET_INSTALL_AT_POWER_ON` | Display attached | Power-ons | Time to the menu |
|---|---|---|---|
| `1` (default) | yes | 15 | 42 to 44 s in 14, 35 s in one |
| `1` (default) | no | 8 | 36 to 38 s |
| line removed | yes | 10 | 32 to 34 s |
| line removed | no | 4 | 32 to 35 s |

So the line costs about 10 s at each power-on of a Pi 5 with a display and about 4 s without one. By Raspberry Pi's documentation the screen is shown after a cold boot only (a restart was not measured here). To remove the line, boot Raspberry Pi OS on the board, run `sudo rpi-eeprom-config --edit`, delete the line and restart; the same command puts it back. With the line removed the bootloader no longer shows the screen by itself; [Raspberry Pi's documentation](https://www.raspberrypi.com/documentation/computers/raspberry-pi.html#NET_INSTALL_AT_POWER_ON) describes the setting and the others next to it. Not measured: a Pi 4, whose bootloader has the same setting.

### Example MAC addresses

Every MAC address in the examples, docs, comments and tests here is made up, from one range:

| Form | Use |
|---|---|
| `02:00:00:00:00:xx` | any machine |
| `<Raspberry Pi OUI>:00:00:xx`, e.g. `dc:a6:32:00:00:04` | where the example needs a Pi's address: the `ui` tells a Pi by the first three bytes (Raspberry Pi's OUIs: `b8:27:eb`, `dc:a6:32`, `e4:5f:01`, `28:cd:c1`, `d8:3a:dd`, `2c:cf:67`, `88:a2:9e`, `98:fe:54`) |

`xx` numbers the machine: one machine keeps one address, two machines differ. File names take the hyphen form (`ipxe/hosts/02-00-00-00-00-01.ipxe`). Why this range: `02` sets the locally administered bit, so no network card is sold with such an address and an example cannot be a real board's; most examples here already used it. The IEEE documentation block of RFC 7042 (`00:00:5e:00:53:xx`) was not taken: it lies under IANA's own OUI, so it cannot show a Pi's address. `.github/scripts/check-example-macs.py` (run by the lint workflow) fails on any other address in a tracked file; the few that must be real (the Wi-Fi firmware's fallback address, `b8:27:eb:74:f2:6c`) are in its allow-list with the reason.

## Design rules

The builds follow these rules for every platform they serve (x86 BIOS and UEFI, Pi 3, Pi 4, Pi 5). A platform that cannot follow one has a row in [UPSTREAM.md](UPSTREAM.md) with the hardware reason.

- **R1, one rule for all platforms.** A design question is answered for every platform; exceptions name their hardware reason.
- **R2, OS console.** The firmware always describes the serial console to the OS (`stdout-path` in the device tree, the SPCR table under ACPI). One build setting, `CONSOLE_MAIN`, chooses the main console for every Pi under both firmwares: `auto` (upstream behaviour) makes the display the main console when one is connected, `serial` keeps serial main with the display second.
- **R3, hardware description.** The firmware hands the OS what unmodified firmware would: Raspberry Pi's own device tree (or ACPI where EDK2 defaults to it). Both firmwares also publish the UEFI variable `FdtFile` with the name of the board's upstream Linux tree; an OS that needs that tree loads it itself (iPXE: `fdt <folder>/${efi/FdtFile:string}`), from `rpi/upstream/` in the TFTP root.
- **R4, settings.** One setting per topic, valid for every Pi family, with a per-family override only where a family really differs.
- **R6, tests.** A change to a shared rule is tested on each platform family it touches; what was tested is in the commit message, and untested platforms are named there.

## Tested on

| Platform | Firmware | Status |
|---|---|---|
| Raspberry Pi 5 (8 GB, revision C1) | U-Boot, UEFI | network boot, netboot.xyz, Fedora CoreOS, Alpine, Raspberry Pi OS and Ubuntu over NFS |
| Raspberry Pi 4 B | U-Boot, UEFI | network boot, netboot.xyz, Fedora CoreOS, Raspberry Pi OS on iSCSI (both firmwares) and over NFS (U-Boot); the newest device trees (Linux 7.3) not yet |
| Raspberry Pi 3 B | U-Boot, UEFI | network boot, netboot.xyz; the newest device trees not yet |
| x86-64, BIOS and UEFI | iPXE in QEMU/KVM | netboot.xyz, NFS and iSCSI roots, TLS 1.3 downloads; `ipxe.kpxe` on real network cards not yet |
| Pi 500, CM5, Pi 5 revision D0 | | device trees shipped, not tested |

## Building

All build settings are in [build.env](build.env): source commits, the device tree release, `CONSOLE_MAIN`, `RPI5_FAN`, iPXE options, UEFI defaults, and the base image of every Dockerfile as `name:tag@sha256:<digest>` (`IMAGE_*`: the tag for the reader, the digest of the multi-architecture index for the pull, so a registry that moves the tag changes nothing until the digest here is changed). It is the only file that gives them a value: no script, Dockerfile, compose file or workflow has a default of its own, and a build that is not given one of its settings stops and names it ([build-info/settings.sh](build-info/settings.sh)). A push to `main` that changes an image's directory, or a setting in `build.env` that the image takes, rebuilds that image ([.github/workflows/](.github/workflows/)); a change to another image's setting finds the image's inputs built already and builds nothing ([inputs-built](.github/actions/inputs-built/action.yml)). A push that takes an image's inputs back to an earlier state (a revert) also builds nothing, and pins the image that was built from that state: every image names its commit in the label `org.opencontainers.image.revision`. Each build workflow first runs the whole lint ([lint.yml](.github/workflows/lint.yml): shellcheck, actionlint, the patch-row, settings, base image digest and stage-cleanup checks, compose files) on the commit it builds, and builds nothing when it fails. A push of `UPSTREAM.md`, `UPSTREAM-TRACKING.md` or `.github/upstream-watch.json` starts the build workflows too: the lint compares them with `build.env`, the patches and the actions, so one of them may be all that the repair of a failed lint touches (after a repair in any other file outside an image's paths, start its workflow by hand); images whose inputs are built already are not built again. A build that no longer applies a patch fails.

The Pi firmware can also be built on any Docker host with the same settings:

```bash
cd rpi-uboot-build
docker compose --env-file ../build.env run --rm rpi-uboot-build        # all models, output in ./out
MODEL=rpi5 docker compose --env-file ../build.env run --rm rpi-uboot-build
```

`rpi-uefi-build/` works the same way; the other directories build with `docker build` (see their READMEs), given the settings their Dockerfile declares as ARG, from the top of the repository:

```bash
set -a; . ./build.env; set +a; . build-info/settings.sh
docker build $(settings_args nfs-build/Dockerfile | sed 's/^/--build-arg /') \
  --build-context build-info=build-info -t local/pxe-nfs nfs-build
```

**The time compiled into the Pi firmware.** U-Boot, EDK2, Trusted Firmware-A and the iPXE driver inside the UEFI firmware each compile in a build time, which would make every build of the same sources a different file. CI gives them the time of the commit it builds instead, in the variable [`SOURCE_DATE_EPOCH`](https://reproducible-builds.org/docs/source-date-epoch/) ([source-date-epoch.sh](.github/scripts/source-date-epoch.sh) is the one place that says which time), so two builds of one commit give the same `u-boot-<model>.bin`, `bl31-<model>.bin` and `RPI_EFI.fd` and can be compared by hash. So the date in the firmware's banners, and the time a UEFI firmware starts its clock from when it finds no valid time, are those of the commit; when the image was really built is `built` in its [build record](#build-and-settings-records), where `SOURCE_DATE_EPOCH` is listed as an option of each of these components. A build by hand without the variable takes the current time. To get CI's time (before the image is built: the UEFI build image compiles the iPXE driver, so add `--build` when it exists already):

```bash
export SOURCE_DATE_EPOCH="$(bash ../.github/scripts/source-date-epoch.sh)"     # in rpi-uboot-build/ or rpi-uefi-build/
docker compose --env-file ../build.env run --build --rm rpi-uefi-build
```

For the same U-Boot as CI's, also set `UBOOT_VERSION_SUFFIX` to `-pxe-<first seven digits of the commit>`; the UEFI firmware needs nothing else.

The iPXE binaries of [ipxe-build](ipxe-build/) are not covered: their version label holds the time of the build.

After a successful build, CI also writes the new image tag into the private repository that deploys these images (step "Pin the image", deploy key in the secret `STACKS_DEPLOY_KEY`). In a fork without that secret the step only prints a warning. Only a run for `main` (a push, or a manual run on `main` with the `ref` input empty) tags `latest` and pins; a manual run with another `ref`, or on another branch, pushes the image tagged with its commit only (CoreOS: pushes nothing) (`gh workflow run build-rpi-uefi.yml --ref main -f ref=<branch>` builds a branch for a test). A push to `main` whose build inputs an existing image already holds (a change to another image's setting, or a revert) builds nothing, and `latest` and the pin go to that existing image (CoreOS: the pin only). The weekly run of the roots workflow does the same for `roots-stage` and `roots-local`: it builds one only when its inputs are not built yet, and pins `roots-local` again, also over a pin that was set by hand. Runs of one workflow wait for each other, so an older build cannot overwrite a newer pin. A pin set back by hand in the deploying repository holds only until the next of these runs for that image; a rollback that is to stay is a revert here, which pins the earlier image by itself.

GitHub stops scheduled workflows (the daily CoreOS build and the upstream watch) after 60 days without activity in a repository; then run them by hand or push.
