# coreos-build

Boot files for [Fedora CoreOS](https://fedoraproject.org/coreos/) over the network: iPXE scripts that boot Fedora CoreOS stable as a live system (it runs from RAM) on x86-64 and aarch64, Raspberry Pi 5 included, under U-Boot and UEFI, and the extra initrd a Pi 5 needs for each release. Kernel, initramfs and root file system come unmodified over HTTPS from `builds.coreos.fedoraproject.org`; only the scripts, the extra initrd and your Ignition config come from your TFTP server.

Image: `ghcr.io/vholck/pxe-builds/coreos` (tags: a hash of its content, and `latest`). It is rebuilt daily and changes only when a new stable release appears.

## A stage image

The image runs no service. At start it copies its files into the TFTP root mounted at `/out`, then exits. Run it once whenever the TFTP server is set up or started, and after pulling a new tag.

It publishes:

| Path in the TFTP root | What |
|---|---|
| `ipxe/fcos.ipxe` | Boots Fedora CoreOS as a live system |
| `ipxe/custom/custom.ipxe` | A small menu with a *Fedora CoreOS stable* entry and, on x86, *Windows PE command prompt (rescue)*, for netboot.xyz's "Custom URL Menu" (see below) |
| `ipxe/coreos/fedora-coreos-stable.ipxe` | Sets `fcos_version` to the newest stable release; written at build time |
| `coreos/initrd/fedora-coreos-<version>-aarch64.cpio` | Extra initrd for the Pi 5, one per release, for the last six stable releases |
| `coreos/ignition/README.txt` | How to add Ignition configs |
| `build-info/coreos/` | `build.json` and `settings.json` (see [Records](#records)), `releases` (each release and whether it has an extra initrd), `files.sha256`, and the manifest `published-files` |

How it copies:

- Each file is written under a temporary name and renamed, so a client never downloads a half-written file. Files and directories are owned by `PUID:PGID`.
- Files of the same name are overwritten at every start: do not edit the published files; put your own scripts elsewhere.
- It deletes only files that are listed in its own manifest, `build-info/coreos/published-files`, from the previous run and that this version no longer ships (for example the extra initrds of releases that dropped out of the last six). Other files in the TFTP root, and your files in `coreos/ignition/`, are never touched. Other stage images can publish into the same TFTP root at the same time.

### Environment and mounts

| Variable | Default | Required | Meaning |
|---|---|---|---|
| `PUID` | `500` | no | Owner (user id) of the published files and directories |
| `PGID` | `500` | no | Group id for the same |

| Container path | What goes there |
|---|---|
| `/out` | The TFTP root: a host directory you mount, which your TFTP server serves |

No ports and no added capabilities.

### Records

The image writes the two [build and settings records](../README.md#build-and-settings-records) into `build-info/coreos/` of the TFTP root:

- `build.json` is written when the tree is assembled and is copied like every other published file (it is in the manifest). It has one component per Fedora CoreOS release the image carries (`Fedora CoreOS`, the release as its `version`), with the option `extra initrd (aarch64)`: `built: coreos/initrd/<file>` or `none needed`. Its build setting `KEEP` is the number of releases kept.
- `settings.json` is written by the container at every start and replaced at the next. It is not shipped and not in the manifest, so the cleanup never deletes it.

| Setting | Default |
|---|---|
| `PUID` | `500` |
| `PGID` | `500` |

### Example

```sh
docker run --rm -e PUID=1000 -e PGID=1000 \
  -v /path/to/tftp-root:/out \
  ghcr.io/vholck/pxe-builds/coreos:latest
```

In compose, as a one-shot service:

```yaml
services:
  coreos-stage:
    image: ghcr.io/vholck/pxe-builds/coreos:latest
    restart: "no"
    environment:
      PUID: "1000"
      PGID: "1000"
    volumes:
      - /path/to/tftp-root:/out
```

### Keeping the release on the boot server

By default every boot fetches Fedora's kernel, initramfs and root file system (about 900 MB per architecture) from `builds.coreos.fedoraproject.org`. The image's mirror mode keeps a copy of the newest stable release where an HTTP server on the boot server serves it; `fcos.ipxe` then loads all three from there, and a boot needs no internet connection. A second one-shot service of the same image:

```yaml
  coreos-mirror:
    image: ghcr.io/vholck/pxe-builds/coreos:latest
    restart: "no"
    environment:
      COREOS_MODE: mirror
      COREOS_MIRROR_ARCHES: "aarch64 x86_64"
      PUID: "1000"
      PGID: "1000"
    volumes:
      - /path/to/tftp-root:/out
      - /path/to/matchbox/assets:/mirror
```

| Setting | Default | Meaning |
|---|---|---|
| `COREOS_MODE` | `stage` | `mirror` runs this mode instead of publishing the TFTP files |
| `COREOS_MIRROR_ARCHES` | empty | Architectures to keep: `aarch64`, `x86_64` or both. Empty: nothing is kept, and copies made earlier are removed |
| `COREOS_MIRROR_URL` | `http://${next-server}:8080/assets/fedora-coreos` | Where machines find the directory `fedora-coreos/` of the mount `/mirror`. iPXE expands it (`${next-server}` is the TFTP server); the default fits a [Matchbox](https://matchbox.psdn.io/) on the boot server with `/mirror` as its assets directory. In a compose file write `$${next-server}` |

- The files keep Fedora's names, in `fedora-coreos/` (the directory Matchbox's own `get-fedora-coreos` script uses). Each is checked twice before it is used: against the sha256 in Fedora's `meta.json` of the release, and against Fedora's detached signature (see [Signatures](#signatures)).
- The mode writes `ipxe/coreos/mirror.ipxe` in the TFTP root, naming the release per architecture once all three files are in place. `fcos.ipxe` loads from the boot server only when the release it boots is that one; any other release (`fcos_version`), and every release while a download is running or after it failed, comes from Fedora. If the kernel or initramfs does not load from the boot server, Fedora's are tried.
- A new release in the image is downloaded at the next start (the image is rebuilt when Fedora publishes one), and the previous one is removed after that: allow twice the space for a short time. A release already in place needs no internet connection at start.
- Only files named in the mode's own markers (`fedora-coreos/.mirror-<arch>`) are ever deleted.
- Nothing should wait for this service (no `depends_on` on it): the stage mode publishes the boot files without it.

#### Signatures

Fedora signs every Fedora CoreOS file with the key of the release's Fedora major version and publishes the signature beside it (`<file>.sig`). The mirror mode fetches it with each file and checks it with `gpgv` against the Fedora signing keys built into the image (`/usr/share/coreos-mirror/fedora-signing-keys.gpg`): the keyring [coreos-installer](https://github.com/coreos/coreos-installer) checks the same signatures with (its `src/signing-keys.asc`, at the commit pinned in [build.env](../build.env)).

- The three files of an architecture are fetched under temporary names and checked (sha256, then signature) before any of them is put in place. When one fails, the release is not kept for that architecture: what was fetched for it is deleted, `mirror.ipxe` does not name it, its machines load the release from Fedora, and the container exits with an error. The log says which check failed, for example:
  - `aarch64: fedora-coreos-<version>-live-rootfs.aarch64.img: BAD SIGNATURE: the file does not match its signature by key <key id>`: the file (or its signature) is not what Fedora signed.
  - `aarch64: fedora-coreos-<version>-live-kernel.aarch64: UNKNOWN KEY: signed with key <key id>, which is not among the Fedora signing keys of this image ...`: the release is signed with a key the image lacks, usually the first release of a new Fedora major version on an image whose keyring is too old.
  - a sha256 mismatch, a missing signature file or a failed download are logged the same way.
- An architecture whose files are in place is marked as checked (first line of `fedora-coreos/.mirror-<arch>`: `<version> signatures-checked`) and needs no internet connection at the next start. A copy made by an image from before the signature check has a marker without it: the next start fetches the three signatures once and checks the files in place; if that fails, the copy stays but `mirror.ipxe` no longer names it.
- The image's other run-time settings are unchanged; there is no setting to turn the check off.

**Updating the keys.** The keyring is a build setting: `COREOS_SIGNING_KEYS_COMMIT` (a commit of coreos-installer) and `COREOS_SIGNING_KEYS_SHA256` (the sha256 of `src/signing-keys.asc` at that commit) in [build.env](../build.env). coreos-installer adds the key of the next Fedora major version when Fedora branches it, months before Fedora CoreOS stable moves to it. To take it: pick the new commit (a release tag of coreos-installer is a good choice), check what the file changed (`git diff <old> <new> -- src/signing-keys.asc`, each key block carries a `Comment: RPM-GPG-KEY-fedora-<N>-primary` line; Fedora publishes the same keys at [fedoraproject.org/security](https://fedoraproject.org/security/)), then set both values:

```sh
c=<commit>
curl -fsSL "https://raw.githubusercontent.com/coreos/coreos-installer/$c/src/signing-keys.asc" | sha256sum
```

The image build fails when the file does not have the sha256 given, and prints the keys it contains.

## Booting CoreOS

The scripts expect an iPXE with HTTPS support that was loaded from the same TFTP server (they use `${next-server}`), such as the builds in [ipxe-build](../ipxe-build/README.md).

- **From netboot.xyz:** ipxe-build's [netbootxyz.ipxe](../ipxe-build/tftp/ipxe/netbootxyz.ipxe) sets netboot.xyz's `custom_url` to `ipxe/custom/` on the TFTP server. Then: netboot.xyz main menu → *Custom URL Menu* → *Fedora CoreOS stable*.
- **Windows PE (rescue):** the same menu has, on x86 machines, *Windows PE command prompt (rescue)*. It chains `http://<server>:8080/ipxe?rescue=windows-pe&arch=<arch>`: a [Matchbox](https://matchbox.psdn.io/) on the boot server with a group whose selector is `rescue: windows-pe` decides what boots (wimboot, `boot.wim` and the other files of a Windows ISO, and a `winpeshl.ini` of your choice). Without such a group the item says so and returns to the menu. Leaving the menu frees every loaded image first: under UEFI wimboot hands every image still loaded to Windows PE as a file.
- **Always, for one machine:** with ipxe-build's [boot.ipxe](../ipxe-build/tftp/ipxe/boot.ipxe), put a per-machine script in `ipxe/hosts/<mac>.ipxe` (MAC lower-case with hyphens, e.g. `ipxe/hosts/02-00-00-00-00-01.ipxe`):
  ```
  #!ipxe
  chain tftp://${next-server}/ipxe/fcos.ipxe
  ```
  Before the `chain` line the script may `set fcos_version <release>` (one of the last six for a Pi 5; any stable release elsewhere) and `set fcos_kargs <kernel arguments>`.
- **From your own iPXE scripts:** chain `ipxe/fcos.ipxe` the same way. If you run Matchbox yourself, a CoreOS profile per release works too; on aarch64 it must add that release's extra initrd from `coreos/initrd/` and `rd.driver.pre=rp1_pci`, as `fcos.ipxe` does.
- **Install to disk:** boot live, then `sudo coreos-installer install /dev/<disk> --ignition-file ...` as usual.

`fcos.ipxe` needs a 64-bit machine. When a step fails it requests a file that does not exist under `ipxe/log/` (for example `ipxe/log/fcos-failed-<version>`, or `ipxe/log/fcos-mirror-failed-<version>` when the copy on the boot server did not load), so the failure shows in the TFTP server's log. On failure it frees what it loaded and waits up to 10 seconds for a key before it returns.

### Ignition

A machine gets its Ignition config from the TFTP root, the first of:

1. `coreos/ignition/<mac>.ign`: MAC lower-case with hyphens, e.g. `coreos/ignition/02-00-00-00-00-01.ign`
2. `coreos/ignition/default.ign`: for every machine without its own file

Without either, the live system starts without a config. The files must be Ignition JSON (spec 3.x); write them in Butane and convert with `butane`. They are yours: the stage image never changes or deletes them.

iPXE hands the file to the kernel as `/config.ign` inside an initrd, which CoreOS reads like a config embedded with `coreos-installer pxe ignition wrap`. `ignition.config.url=tftp://...` is not used: Ignition does not retry TFTP, and on a Pi 5 the network comes up too late (emergency mode in two of three tests).

### Console and device tree

- **No `console=` argument.** On a Pi 5 the device tree decides: the GPIO serial pins when no display is connected, the display otherwise (see the [rpi-uboot-build](../rpi-uboot-build/README.md) and [rpi-uefi-build](../rpi-uefi-build/README.md) READMEs). Add one with `fcos_kargs` if needed.
- **Device tree (aarch64):** Fedora's kernel needs the upstream Linux device tree on a Raspberry Pi; with Raspberry Pi's own tree the Pi 5 has no Ethernet or USB. When the firmware names the board's tree in the UEFI variable `FdtFile` (U-Boot and the UEFI firmware built in this repository do), `fcos.ipxe` loads `rpi/upstream/<FdtFile>` from the TFTP server. The rpi-uboot image publishes these trees (see [dts/README.md](../dts/README.md)). A machine without the variable keeps what its firmware hands over; if the file is missing, the firmware's tree is used.

- **Wi-Fi on a Raspberry Pi 3 or 4:** Fedora CoreOS does not ship the firmware files of the on-board Wi-Fi chip (package `brcmfmac-firmware`), so the kernel logs `brcmfmac ... probe ... failed with error -110` some seconds after the switch to the real root and there is no `wlan0`. The boot does not wait for it. The line `mmc1: Controller never released inhibit bit(s)` with a register dump earlier in the boot comes from the same controller on every kernel tried and is harmless (Debian with the firmware package prints it and has working Wi-Fi). Layer the package if Wi-Fi is wanted.

## Why the Pi 5 needs an extra initrd

The Pi 5's Ethernet is behind the RP1 chip, which needs the `rp1_pci` driver. The CoreOS live initramfs contains the other RP1 drivers (clock, pinctrl, the Cadence MAC) but not `rp1_pci`: dracut's list of arm driver directories does not include `drivers/misc`. Without it the initramfs never gets a network and waits for its root file system forever. Not reported to dracut yet (`UPSTREAM-TRACKING.md`).

[build-extra-initrd.sh](build-extra-initrd.sh) takes `rp1_pci.ko` (and any module it needs that the initramfs lacks) from the release's own kernel package (Fedora koji) and regenerates the module lists over the initramfs's module tree. The kernel unpacks the extra initrd after the main initramfs, so its module lists replace the originals: the archive fits exactly one release. `fcos.ipxe` adds it on every aarch64 machine, with `rd.driver.pre=rp1_pci`; on machines without an RP1 the driver finds no device and does nothing.

When a release's initramfs already has `rp1_pci` (the fix landed), the script writes a `.none` marker instead, no archive is published, and `fcos.ipxe` boots without an extra initrd. A release older than the last six has no archive either: `fcos.ipxe` says so and boots without it, and a Pi 5 then gets no network.

## How it is built

[build-coreos.yml](../.github/workflows/build-coreos.yml) runs daily, on a push to this directory and by hand:

1. [assemble.sh](assemble.sh) reads the stable release list, takes the extra initrds built earlier from the GitHub release `coreos-extra-initrds`, and builds the missing ones with this directory's [Dockerfile](Dockerfile) (a Fedora image whose entrypoint is `build-extra-initrd.sh`).
2. New extra initrds are uploaded to that release, so each is built once. An asset is named `fedora-coreos-<version>-aarch64-<key>.cpio` (or `.none`): the key is a hash of what makes the file besides the Fedora CoreOS release (`build-extra-initrd.sh`, `Dockerfile` and its base image `IMAGE_FEDORA`), so a change to one of them builds the extra initrds of all six releases again; the image gets them under their names without the key, and a new image is pushed only when a file came out different. Old assets stay in the release (nothing deletes them; about 3 MB each): those of releases that dropped out of the last six, those with another key, and those from before the key was part of the name. They are not used; one with an earlier key is used again when that change is reverted.
3. The tree is checked with [check.sh](../build-info/check.sh) and packaged with [Dockerfile.stage](Dockerfile.stage) (Alpine with `jq`, `curl` and `gpgv`, the Fedora signing keys of the mirror mode, entrypoint [stage.sh](stage.sh), which runs [mirror.sh](mirror.sh) in mirror mode). The image tag is a hash of the published files (without `build.json`, which names the CI run), of `stage.sh`, `mirror.sh`, `Dockerfile.stage`, `record.sh` and `settings.sh`, and of the build settings below: when an image with that tag exists, nothing is pushed; otherwise the new image is pushed. The signing keys are fetched and checked on every run, also when nothing is pushed.

Build settings, in [build.env](../build.env) (the only place that sets them; `build.json` records them):

| Setting | What |
|---|---|
| `COREOS_SIGNING_KEYS_COMMIT` | Commit of coreos-installer whose `src/signing-keys.asc` becomes the mirror mode's keyring; `build.json` has it as the commit of the component `Fedora signing keys (mirror mode)` |
| `COREOS_SIGNING_KEYS_SHA256` | sha256 that file must have; the build fails otherwise |
| `IMAGE_FEDORA` | Base image of the tools that build the extra initrds; part of their key (step 2), not in `build.json` |

GitHub stops scheduled workflows in a repository without activity for 60 days; then run the workflow by hand or push.

By hand, on any Docker host, from the top of the repository (the base images come from [build.env](../build.env)):

```sh
set -a; . ./build.env; set +a; . build-info/settings.sh
docker build $(settings_args coreos-build/Dockerfile | sed 's/^/--build-arg /') -t coreos-build coreos-build
bash coreos-build/assemble.sh <store> <out>   # <out>/tftp is the tree; <store> keeps the built extra initrds (names with the key)
docker run --rm -v "$PWD/out:/out" coreos-build fedora-coreos 45.20261030.3.1 /out   # one release only
```

`assemble.sh` stops when the `coreos-build` image holds another `build-extra-initrd.sh` than the directory; after a change to the `Dockerfile` or `IMAGE_FEDORA` it does not notice an old image, so build the image again first. It needs Docker and `jq`, and reads `KEEP` (number of releases, default 6), `BUILD_IMAGE` (default `coreos-build`), the `BUILT_BY_*` variables of [build-info](../build-info/README.md) and the build settings (`set -a; . ./build.env; set +a` first) from the environment. To make the stage image from the tree, put `<out>/tftp`, `stage.sh`, `mirror.sh` and `build-info/record.sh` in one directory and run, from the top of the repository:

```sh
set -a; . ./build.env; set +a; . build-info/settings.sh
docker build $(settings_args coreos-build/Dockerfile.stage | sed 's/^/--build-arg /') \
  --build-context build-info=build-info -f coreos-build/Dockerfile.stage <that directory>
```

## Differences from upstream

Fedora's live PXE files are used unmodified (optionally from a copy on the boot server, checked against Fedora's sha256 and signatures). Added: the extra initrd with `rp1_pci` on aarch64, the Ignition config handed over as an initrd instead of `ignition.config.url`, no `console=` argument, and the newest stable release followed daily. Reasons for each: [UPSTREAM.md, Fedora CoreOS](../UPSTREAM.md#fedora-coreos-coreos-stage).
