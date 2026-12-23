# roots-build

Ready-made root file systems for diskless machines that mount their root over NFS: built in CI from the scripts here, versioned, and published as release assets of this repository. A small stage image puts a chosen version into an NFS server's read-only directory. A [local build image](#local-build-image) builds roots that may not be published on the NFS server's own host, from the distributor's download.

| Root | Architecture | Kernel | For |
|---|---|---|---|
| `debian-arm64` | arm64 | Debian 13 (trixie) with the kernel from `trixie-backports` | Raspberry Pi 3, 4 and 5 on the upstream device tree, other arm64 machines |
| `debian-amd64` | amd64 | Debian 13 (trixie) with its own kernel | x86-64 PCs (BIOS and UEFI) and VMs |

The Pi needs the backports kernel: Debian 13's own 6.12 stops early in its boot on a Pi 3 with current Pi firmware and has no driver for the Pi 5's Ethernet.

## What is in a root

Built by [get-debian-root.sh](get-debian-root.sh) with debootstrap from Debian's archive as it is on the day of the build (packages checked against Debian's archive key). Its header lists everything it does; in short:

- Debian's kernel and an initramfs that mounts an NFS root on any machine: all drivers (`MODULES=most`), the NFS client, overlay, and the network drivers of every machine the root is for.
- A script in that initramfs, `scripts/nfs-top/bootif-final-name`, for boot scripts that name the boot interface by its MAC address (`BOOTIF=01-<mac>`) and give no interface in `ip=`. Debian's initramfs-tools looks the interface up by that address, keeps the name it has at that moment, and only then waits for udev; when udev renames the interface a moment later (`eth0` to `end0` on a Raspberry Pi, to `enp1s0` or similar on a PC), every further try asks for the old name and the boot hangs (`ipconfig: eth0: SIOCGIFINDEX: No such device`, `Waiting up to 180 secs for eth0 ... Failure`). The script runs before that lookup, waits until the interface is there and udev has finished with it, and prints `Success: boot interface <mac>: <name>` (or `<old> is now <new>` when it saw the rename). Initramfs-tools 0.148.4 (Debian 13) to 0.151 (sid) have the same code; see [UPSTREAM.md](../UPSTREAM.md#debian-roots-roots-build). For a root of your own with initramfs-tools: copy the script, or name the interface in `ip=` (sixth field) where all machines on the root have the same name, or add `net.ifnames=0` (no rename; the running system then uses kernel names such as `eth0` too).
- `boot/netboot/vmlinuz` and `boot/netboot/initrd.img`: the newest kernel and initramfs under fixed names (`boot/netboot/version` holds the version), kept current by a hook at every kernel update. A boot script loads them from there over NFS.
- systemd-networkd keeps the address the initramfs set (the boot loader's lease, passed as `ip=` on the kernel command line) and renews that lease by DHCP, with the MAC address as client identity.
- `systemd-timesyncd`, on: the clock is set from the NTP servers the DHCP lease names, otherwise from Debian's pool (`0.debian.pool.ntp.org` to `3.debian.pool.ntp.org`, which needs a way out to the internet). A machine without a battery-backed clock (a Raspberry Pi 3 or 4, a Pi 5 without the battery) otherwise starts with a time that is hours or years off, and `apt` and TLS refuse to work. On a network with neither, name a server in `/etc/systemd/timesyncd.conf.d/`.
- `overlayroot`: with `overlayroot=tmpfs` on the kernel command line, a RAM layer goes over the read-only root (shared mode).
- SSH server on. **No SSH key and no password**: these are handed in at boot (below). **No SSH host keys**: every machine makes its own when it boots ([SSH host keys](#ssh-host-keys)).
- An empty machine ID and no `/etc/hostname`, so every machine on a shared root gets its own ID and its name from the kernel command line.
- Wi-Fi tools: `iw`, `wpasupplicant` and `wireless-regdb`; arm64 also has the Raspberry Pi Wi-Fi firmware (`firmware-brcm80211`). No network is configured: to join one, write `/etc/wpa_supplicant/wpa_supplicant-wlan0.conf` and a systemd-networkd `.network` file for `wlan0`, and enable `wpa_supplicant@wlan0.service`.
- `/etc/pxe-root-build`: suite, architecture, kernel source and version, build date (UTC) and the source commit.

## Release assets and tags

Each build of a root is a prerelease `root-<name>-<tag>`, with the tag `<YYYYMMDD>-<commit>` (build date in UTC, seven-digit commit of this repository), for example `root-debian-arm64-20261201-abc1234`. Its assets:

| Asset | Content |
|---|---|
| `<name>-<tag>.tar.zst` | The root: a tar archive with numeric owners, modes, special files and extended attributes (file capabilities), zstd-compressed |
| `<name>-<tag>.tar.zst.sha256` | Its SHA-256, in `sha256sum` format |
| `<name>-<tag>.packages` | The installed packages and versions (`dpkg-query -W`) |
| `<name>-<tag>.info` | `KEY=value` lines: name, tag, the contents of `/etc/pxe-root-build`, `ARCHIVE_BYTES`, `UNPACKED_BYTES` (disk use of the unpacked root), `SHA256` |

Download URL: `https://github.com/vholck/pxe-builds/releases/download/root-<name>-<tag>/<asset>`.

Builds run on a push to `main` that changes the build scripts, every Monday (Debian point releases and security updates), and by hand ([build-roots.yml](../.github/workflows/build-roots.yml), with an optional `ref`). Native runners: arm64 roots on arm64, amd64 roots on x86. A second run on the same day and commit publishes nothing new.

Before a root is published, [check-root.sh](check-root.sh) tests it: kernel and initramfs in `boot/netboot/`; the initramfs holds `nfs`, `nfsv3`, `overlay` and the network drivers (arm64: `genet` for the Pi 4 (the module of the bcmgenet driver), `smsc95xx` and `lan78xx` for the Pi 3, `macb`, `rp1_pci` and `irq_bcm2712_mip` (the MSI controller of its PCIe link to the RP1) for the Pi 5 when the kernel has them; amd64: `e1000`, `e1000e`, `r8169`, `igb`, `virtio_net`), a driver built into the kernel counts; the initramfs holds `scripts/nfs-top/bootif-final-name`; `iw`, `wpa_supplicant` and `regulatory.db` present; empty `/etc/machine-id`, and no `/var/lib/dbus/machine-id`, `/etc/hostname` or `/root/.ssh/authorized_keys`; no SSH host key in `/etc/ssh`, and something that makes the keys at boot: `sshd-keygen.service` with its drop-in `every-boot.conf` (the three condition lines of [SSH host keys](#ssh-host-keys)), wanted by an enabled `ssh.service` or `ssh.socket`, or an `ssh.service` drop-in that runs `ssh-keygen -A` before sshd. It runs by hand as well: `sudo sh check-root.sh <root dir> <arch>`.

## Tested releases and retention

A new build is published as a **prerelease**: built and checked by `check-root.sh`, but not yet booted on hardware. Once a version has booted on the machines it is for, it is turned into a full release (`gh release edit root-<name>-<tag> --prerelease=false --latest=false`). GitHub may still move the "Latest" mark to it (seen 2026-12-01 despite `--latest=false`); check `gh api repos/<owner>/<repo>/releases/latest --jq .tag_name` afterwards and give the mark back with `gh release edit <tag> --latest`. Pin full releases only.

| Kind | Kept per root | Older ones |
|---|---|---|
| Prerelease (untested build) | the newest **4** | deleted with their tags at the next build |
| Full release (tested on hardware) | the newest **3** | deleted with their tags at the next build |

The workflow does not know which version you have pinned. A full release stays available until three newer versions have been tested; **a pin on a prerelease disappears after four newer builds** (weekly builds: about a month). A root that is already staged keeps working (the stage image does not download it again), but a new NFS host or a lost data directory could not get it any more.

To hear about new builds, watch this repository's releases (GitHub: Watch → Custom → Releases) or follow `https://github.com/vholck/pxe-builds/releases.atom`.

### Moving to a new version

1. Stage it without switching machines to it: run the stage image once with `ROOT_TAG=<new tag>` and `ROOT_ACTIVATE=0`. It lands in `ro/<name>@<tag>/`; `<name>@current` stays where it was.
2. Boot a test machine from `ro/<name>@<tag>` (its own boot entry or kernel command line) on each kind of machine the root is for.
3. Pin it: set the tag as the stage service's `ROOT_TAG` and run that service again. It finds the version in place and moves `<name>@current`; the NFS server mounts the new version for new clients.
4. Restart the machines on the shared root, then remove old versions with the NFS server's tool (`nfs-root prune <name>`, [nfs-build/README.md](../nfs-build/README.md)).

## Stage image

`ghcr.io/vholck/pxe-builds/roots-stage` (tags: the commit SHA and `latest`), from [Dockerfile.stage](Dockerfile.stage) and [stage.sh](stage.sh) (version directories, markers and `@current` in [lib.sh](lib.sh)): Alpine with curl, zstd, GNU tar and jq. One image for every root; run it once per root as a one-shot service. To build it yourself, from the top of the repository:

```sh
set -a; . ./build.env; set +a; . build-info/settings.sh   # the base image, IMAGE_ALPINE
docker build $(settings_args roots-build/Dockerfile.stage | sed 's/^/--build-arg /') \
  --build-context build-info=build-info -f roots-build/Dockerfile.stage -t local/roots-stage roots-build
```

| Variable | Default | Meaning |
|---|---|---|
| `ROOT_NAME` | none, required | The root, e.g. `debian-arm64` |
| `ROOT_TAG` | empty | The version, e.g. `20261201-abc1234`. Empty: the root is not selected; the container logs `not pinned` and exits 0 |
| `ROOT_URL_BASE` | `https://github.com/vholck/pxe-builds/releases/download` | Where the releases are (a fork or a mirror with the same layout) |
| `ROOT_ACTIVATE` | `1` | `1`: point `<name>@current` at this version. `0`: stage the version only and leave `<name>@current` as it is, to test it on `ro/<name>@<tag>` first ("Moving to a new version") |
| `PUID`, `PGID` | `500` | Owner of what the stage creates outside the root itself: `ro/` when it is missing, the `@current` link, the marker files. The root's own files keep the owners in the archive |

| Mount | What |
|---|---|
| `/out` | The NFS server's data directory, the one that holds `ro/` (in the [nfs image](../nfs-build/README.md), the directory mounted at `/srv/nfs`) |

What it does, all in `/out/ro/`:

1. Removes its own leftovers of an interrupted run for this root (`<name>@*.partial`, temporary links).
2. If `<name>@<tag>/` and its marker `.<name>@<tag>.complete` exist, the version is in place: no download. A `<name>@<tag>/` without the marker was not made by the stage image; it is left alone and the container fails.
3. Otherwise it downloads `<name>-<tag>.tar.zst.sha256` and the `.info`, checks the free space (at least twice the archive, and the unpacked size plus 10 %; it refuses with a message otherwise), and streams the archive straight into `tar` while `sha256sum` reads the same bytes: the archive is never stored. It unpacks into `<name>@<tag>.partial/` with numeric owners, modes, special files and extended attributes, and renames it to `<name>@<tag>/` only when the checksum matched. Then it writes the marker (it holds the checksum).
4. Unless `ROOT_ACTIVATE=0`: points the symlink `<name>@current` at `<name>@<tag>` (relative target): a new link under a temporary name, renamed over the old one, so the link is never missing.

It never changes or deletes a version directory, and never touches `ro/<name>` itself. Any failure exits non-zero and leaves `<name>@current` as it was. Logs start with `[roots-stage]`. The container needs root inside (to set owners) and Docker's default capabilities (`CHOWN`, `MKNOD`, `SETFCAP`).

Example service (Docker Compose):

```yaml
  roots-debian-arm64:
    image: ghcr.io/vholck/pxe-builds/roots-stage:latest
    restart: "no"
    environment:
      ROOT_NAME: debian-arm64
      ROOT_TAG: ${ROOT_DEBIAN_ARM64_TAG:-}
      PUID: "500"
      PGID: "500"
    volumes:
      - ./nfs:/out
```

### Records

The image writes the two [build and settings records](../README.md#build-and-settings-records) into `/out/build-info/roots-stage-<name>/`, next to `ro/`, at every start (also when `ROOT_TAG` is empty), after its checks and before any download. One container runs per root against the same directory, so each root has its own directory, and both files name the image `roots-stage-<name>`.

- `build.json`: written when the image is built, copied there with the root's name filled in. It lists no components: the image ships no source of its own, and the root it stages has its own release assets (`.info`, `.packages`).
- `settings.json`: the settings this run used, replaced at every start.

| Setting | Default | Note |
|---|---|---|
| `ROOT_NAME` | empty | required |
| `ROOT_TAG` | empty | the effect says what is staged, or that nothing is |
| `ROOT_ACTIVATE` | `1` | the effect says whether `<name>@current` moves |
| `ROOT_URL_BASE` | `https://github.com/vholck/pxe-builds/releases/download` | without a trailing `/` |
| `PUID` | `500` | |
| `PGID` | `500` | |

### The `@current` contract

```
ro/debian-arm64@20261124-1111111/     an older version, still used by some machines
ro/debian-arm64@20261201-abc1234/     the version just staged
ro/debian-arm64@current -> debian-arm64@20261201-abc1234
ro/debian-arm64/                      empty directory: the NFS server mounts the target of @current here
```

Clients always mount `ro/<name>`. The NFS server mounts the target of `<name>@current` on `ro/<name>`, and mounts a new target on top when the link changes: new clients get the new version, mounted clients keep reading the old one without stale file handles (a symlink alone does not work: the NFSv3 mount protocol does not follow it). Per-machine copies and layered roots are made from a version directory, never from `ro/<name>`, and stay on it until they are moved to a newer one. Old versions are deleted by the NFS server's tool once nothing uses them, not by the stage image. See [nfs-build/README.md](../nfs-build/README.md).

## Local build image

Some distributions allow changes to their images for your own use but not passing changed images on. Roots of those are not published here. Instead, `ghcr.io/vholck/pxe-builds/roots-local` (tags: the commit SHA and `latest`; `linux/amd64` and `linux/arm64`) builds such a root **on your own host**, from the distributor's own download, into the NFS server's `ro/` directory, with the same layout as the stage image (version directory, marker, `<name>@current`; [lib.sh](lib.sh) is shared by both). Nothing it builds leaves your host, and this repository does not redistribute it.

Raspberry Pi and Ubuntu are trademarks of their owners (Raspberry Pi Ltd, Canonical Ltd). This repository is not affiliated with either. The image holds no part of their systems: only the steps (recipes) that download the distributor's image or packages and change them for a root on NFS, on your host, for your own use.

| Recipe (`ROOTS_LOCAL`) | Architecture | Built from | Version setting | For |
|---|---|---|---|---|
| `raspios` ([local/raspios.sh](local/raspios.sh)) | arm64 | Raspberry Pi OS Lite (64-bit): the image of `downloads.raspberrypi.com`, checked against Raspberry Pi's signature (`.sig`) and its SHA-256 | `ROOT_RASPIOS_VERSION`: the date of an image directory, e.g. `2026-12-18` (the one `raspios_lite_arm64_latest` redirects to is the newest) | Raspberry Pi 3, 4 and 5 with Raspberry Pi's kernel |
| `ubuntu-rpi` ([local/ubuntu-rpi.sh](local/ubuntu-rpi.sh)) | arm64 | Ubuntu Server for Raspberry Pi: the preinstalled image of `cdimage.ubuntu.com` (or `old-releases.ubuntu.com` once Ubuntu has moved it there), checked against Ubuntu's signed `SHA256SUMS` | `ROOT_UBUNTU_RPI_VERSION`: a point release, e.g. `26.04.1`. Supported: 26.04 and its point releases; 26.10 builds, but no machine has booted it yet | Raspberry Pi 3, 4 and 5 with Ubuntu's Pi kernel |
| `ubuntu` ([local/ubuntu.sh](local/ubuntu.sh)) | amd64 | Ubuntu Server, installed with debootstrap from Ubuntu's archive as it was at the start of a given day (Ubuntu's snapshot service, `snapshot.ubuntu.com`; checked against Ubuntu's archive key) | `ROOT_UBUNTU_AMD64_VERSION`: `<release>-<YYYYMMDD>`, e.g. `26.04-20261220`: the release and the day (00:00 UTC) whose archive is installed. Supported: 26.04 only | x86-64 PCs (BIOS and UEFI) and VMs |

Any other Ubuntu release is refused at the start, before anything is downloaded, with a message that names the supported ones; the root counts as failed (exit status 1), and the other listed roots are still built. Releases up to 25.10 cannot be built this way: their Raspberry Pi images have no dracut, and on amd64 their `overlayroot` cannot be installed next to dracut. A newer release is added to the list in its recipe (`UBUNTU_RELEASES`, `UBUNTU_SUITES`) once it has been built.

Every root, whatever the recipe:

- Every package upgraded to the newest in the distributor's archive (`apt-get full-upgrade`, Ubuntu's phased updates included); the build fails when anything is left to upgrade. For `raspios` and `ubuntu-rpi` that is the archive on the day of the build, so the same version built later has newer packages; for `ubuntu` it is the archive of the version's date, so the same version always has the same packages.
- One kernel (`raspios`: one for the Pi 3 and Pi 4, one for the Pi 5): `apt-get autoremove` takes the older kernels the upgrade leaves behind, and every other package nothing depends on any more; the build names what it removed and fails when more than the newest kernel is left. No apt package lists (50 to 250 MB, out of date at the first boot): run `apt-get update` on the machine before the first install. A newer kernel reaches the files the boot script loads, through the system's own hooks as on a machine with a disk: `boot/firmware/kernel8.img` and `initramfs8` (Pi 3 and Pi 4) and `kernel_2712.img` and `initramfs_2712` (Pi 5) in `raspios`; `boot/firmware/current/vmlinuz` and `initrd.img` in `ubuntu-rpi`; `boot/netboot/vmlinuz` and `initrd.img` in `ubuntu`. The build checks that they are the newest kernel and its initramfs.
- An initramfs that mounts an NFS root on any machine of the root's kind: initramfs-tools with all drivers (`MODULES=most`) and the script `bootif-final-name` ([above](#what-is-in-a-root)) in `raspios`; dracut with its NFS and network modules (`hostonly="no"`) in the Ubuntu roots. `overlayroot` for the shared read-only mode (`overlayroot=tmpfs`).
- The wired network keeps the address the initramfs set and renews that lease by DHCP with the MAC address as client identity: systemd-networkd in `raspios` (NetworkManager keeps Wi-Fi only), netplan with `critical: true` in the Ubuntu roots.
- SSH on, **no SSH host keys**: every machine makes its own at boot, as in the published roots ([SSH host keys](#ssh-host-keys)); the build fails when a host key is left, when the distribution's `sshd-keygen.service` is missing, or when no enabled `ssh.service` or `ssh.socket` pulls it in. **No SSH key and no password**: the build fails when an account has a password or an empty password field; the key comes at boot ([Personal settings at boot](#personal-settings-at-boot)). An empty `/etc/machine-id`, no D-Bus machine ID, no `/etc/hostname`. No SD card or disk lines in `fstab`; first-boot dialogs, partition resizing and cloud-init off.
- `/etc/pxe-root-build`: recipe, upstream version, the image's URL and SHA-256 (`ubuntu`: the snapshot's URL and the date of its newest Release file), kernel version, recipe id, the commit of the image that built it, build date. `KEY=value` lines a shell can read with `.`; a value with a space or bracket in it is in single quotes.

The changes per recipe and the reason for each are in [UPSTREAM.md](../UPSTREAM.md#local-build-image-roots-local) and in each recipe's header.

From [Dockerfile.local](Dockerfile.local) and [local-run.sh](local-run.sh): Debian 13 (trixie) with Debian's QEMU user emulation (`qemu-user`, only `aarch64` and `x86_64`), jq, curl, gpgv, xz-utils, rsync, debootstrap and Debian's `ubuntu-keyring`, the recipes in [local/](local/), and the keys the recipes check downloads with: Ubuntu's CD image key from Debian's `ubuntu-keyring`, the Raspberry Pi Downloads Signing Keys from `keyserver.ubuntu.com`; the image build fails unless each key file holds exactly the keys with the fingerprints named in the Dockerfile. To build it yourself, from the top of the repository:

```sh
set -a; . ./build.env; set +a; . build-info/settings.sh   # the base image, IMAGE_DEBIAN_TRIXIE
docker build $(settings_args roots-build/Dockerfile.local | sed 's/^/--build-arg /') \
  --build-context build-info=build-info -f roots-build/Dockerfile.local -t local/roots-local roots-build
```

| Variable | Default | Meaning |
|---|---|---|
| `ROOTS_LOCAL` | empty | The roots to build, separated by spaces or commas, one after the other. Empty: nothing is built; the container writes its records and exits 0 |
| `ROOTS_LOCAL_CPUS` | empty | CPU limit of the build, e.g. `2` or `1.5`. Empty: half of the CPUs the container may use |
| `ROOTS_LOCAL_MEMORY` | empty | Memory limit of the build, in bytes or with `k`, `m`, `g` (1024-based), e.g. `3g`. Empty: half of the host's memory |
| `ROOT_ACTIVATE` | `1` | `1`: point `<name>@current` at each version built or found. `0`: build only and leave `<name>@current` as it is, to test the new version on `ro/<name>@<version>` first ([Moving to a new version](#moving-to-a-new-version)) |
| `ROOT_RASPIOS_VERSION` | empty | Version of `raspios`: the date of an image directory, `YYYY-MM-DD`. Required when `ROOTS_LOCAL` lists `raspios` |
| `ROOT_UBUNTU_RPI_VERSION` | empty | Version of `ubuntu-rpi`: a point release such as `26.04.1` (`26.04` for the first image of a release). Supported: 26.04 with its point releases, and 26.10 (builds, not booted yet); any other is refused at the start. Required when listed |
| `ROOT_UBUNTU_AMD64_VERSION` | empty | Version of `ubuntu`: `<release>-<YYYYMMDD>`, e.g. `26.04-20261220`. Supported: 26.04 only; any other release is refused at the start. Required when listed. The packages are those Ubuntu's archive had at 00:00 UTC of that date, whenever and wherever the version is built; a new date builds a new version with the updates up to then. Today's date is the newest that is accepted: the snapshot service answers a later one with the archive of now |
| `ROOTS_LOCAL_RASPIOS_URL` | empty | Where the Raspberry Pi OS Lite (64-bit) image directories are (a mirror with the same layout). Empty: `https://downloads.raspberrypi.com/raspios_lite_arm64/images` |
| `ROOTS_LOCAL_UBUNTU_CDIMAGE` | empty | Where Ubuntu's current images are. Empty: `https://cdimage.ubuntu.com/releases` |
| `ROOTS_LOCAL_UBUNTU_OLD_RELEASES` | empty | Where Ubuntu's retired point releases are. Empty: `https://old-releases.ubuntu.com/releases` |
| `ROOTS_LOCAL_UBUNTU_SNAPSHOT` | empty | Where the build of `ubuntu` (amd64) installs from: Ubuntu's snapshot service or a copy with the same layout (`<this>/<YYYYMMDD>T000000Z/dists/...`). Empty: `https://snapshot.ubuntu.com/ubuntu`. The build fails when a Release file it got is newer than the version's date |
| `ROOTS_LOCAL_UBUNTU_MIRROR` | empty | The Ubuntu archive that the built `ubuntu` root's `sources.list` names, for updates on a running machine (the build does not download from it). Empty: `http://archive.ubuntu.com/ubuntu` (packages are checked against Ubuntu's archive key, so HTTP is enough) |
| `PUID`, `PGID` | `500` | Owner of what it creates outside a root (`ro/`, links, markers, records) |

| Mount | What |
|---|---|
| `/out` | The NFS server's data directory, the one that holds `ro/` (as for the stage image) |
| `/dev` | The host's `/dev`: the builds use loop devices, whose partitions appear only after the container has started |

It must run **privileged** (`--privileged`, Compose `privileged: true`): it registers CPU emulation with the host's kernel, moves itself into a cgroup of its own and limits it, and the builds use loop devices and chroots. Everything a recipe runs, including the package scripts of the distribution in the chroot, runs as root in that container, which is as much as root on the host: run only an image you trust, and only pinned versions.

What it does at every start:

1. Takes the lock `/out/.roots-local/lock`: a second copy (a run by hand while the service runs) waits until the first has finished.
2. Removes a CPU emulation registration that a run killed before its end left behind (below).
3. Limits itself (below).
4. Writes its records.
5. Builds each listed root (below). A root that fails does not stop the next one; the container then exits 1. Logs start with `[roots-local]`.

### Versions and rebuilds

A root's version directory is `ro/<name>@<upstream version>-<recipe id>`, e.g. `ro/raspios@2026-12-18-1a2b3c4`, with the marker `.<name>@<...>.complete` beside it (the upstream version, the recipe id, the size and the build time) and `<name>@current` as with the stage image ([The `@current` contract](#the-current-contract)). The **recipe id** is the first seven hex digits of the SHA-256 over the recipe's files (the recipe and the files it names on its `# recipe-files:` line), written when the image is built; it is in the image's `build.json`. So:

- a start with the same version and the same image finds the root in place and does nothing but move `@current` (seconds);
- a new upstream version, or an image whose recipe changed, builds a new version directory next to the old one; machines keep using the old one until `@current` moves, and old versions are removed with the NFS server's tool (`nfs-root prune <name>`), never by this image.

A build runs in `ro/<name>@<...>.partial`, with its downloads in `/out/.roots-local/work/`; the free-space check before it wants the root's expected size (the largest earlier build of that root, else the recipe's own figure) plus the downloads and other work files, plus 10 %. On a failure the partial root and the work files are removed. Before that, processes the build started that still use the partial root (a package script's child, a daemon) are ended, after 5 s by force: one that went on writing there would make the removal fail. A stop (`docker stop`, a redeploy that recreates the container) ends the running command of the build and the image then does the same before it exits, also when the stop comes during the cleanup of a failed build; that took 1 to 3 s for partial roots of 0.3 to 3.4 GB on a fast disk, so give the service a stop timeout longer than Docker's 10 s on a slow one (`stop_grace_period: 2m` in Compose, `--stop-timeout 120` with `docker run`). A run killed with no chance to clean up (`docker kill`, the timeout, a host crash) leaves them, and the next start removes them first: the work files, a loop device left attached, and the partial roots of every root this image builds, also of one that `ROOTS_LOCAL` no longer names. The old versions of Raspberry Pi OS and of Ubuntu's point releases stay downloadable (Raspberry Pi keeps every image directory since 2020; Ubuntu moves retired point releases to `old-releases.ubuntu.com`, where the recipe looks too), and Ubuntu's snapshot service keeps the archive of every day since a release came out, so a pinned version can be built again on a new host. Only `ubuntu` is then the same root package for package: the two image recipes upgrade to the archive of the build day.

An image that runs under emulation (the arm64 image on an x86-64 host) refuses to build a root of the host's own architecture: run the image of the host's architecture for that (Docker picks it by itself unless a platform is forced).

Measured on an x86-64 PC (WSL 2, 8 CPUs and 16 GiB given to the build, a fast connection), 2026-12-20:

| Recipe | Version | Download | Build time | Root | Peak disk use |
|---|---|---|---|---|---|
| `raspios` (emulated) | `2026-12-18` | 531 MiB | 3 min 25 s to 4 min 15 s | 1963 MiB | 3.7 GiB |
| `raspios` (emulated), from an older image | `2025-10-02` (the upgrade brings kernel 6.12 to 6.18 and 14 months of updates; the old kernels and their headers are removed again) | 475 MiB | 18 to 20 min | 1813 MiB | 3.3 GiB |
| `ubuntu-rpi` (emulated) | `26.04.1` | 1457 MiB | 19 to 21 min | 2721 MiB | 5.0 to 6.1 GiB |
| `ubuntu` (native) | `26.04-20261215` | packages only | 4 min 15 s to 5 min | 1477 MiB | 2.7 GiB |

The build's processes used at most 2.7 GiB of memory (outside the page cache), while `xz` unpacked the Raspberry Pi OS image with 8 threads; xz holds its threads to a share of the host's memory, and the rest of a build needed less than 300 MiB. Most of the `ubuntu-rpi` time is the upgrade of a four-month-old image and dracut, both emulated. A host with fewer CPUs, or a version further behind the archive, takes longer.

### CPU emulation

A root for another architecture than the host's (an arm64 root on an x86-64 host, or the other way round) runs its programs under QEMU user emulation, registered with the host kernel's `binfmt_misc`.

- If the host already has a registration for that architecture (named `qemu-aarch64` or `qemu-x86_64`, or any other enabled one with the same ELF header pattern: from Docker Desktop, `tonistiigi/binfmt`, the host's own `qemu-user-binfmt` package or a test by hand), the image uses it and never changes or removes it. Without the `F` flag that registration's interpreter has to be inside the root; the log warns about it.
- Otherwise it registers the QEMU of its own image (Debian's line from `qemu-user-binfmt`, flags `OPF`) under a name of its own, `roots-local-qemu-<machine>-<random>`, and removes it again when the run ends, also on `docker stop`. A registration of another run of this image (a second deployment on the same host with its own data directory) does not count as "already there": each run adds and removes its own, so neither pulls the other's away mid-build.
- Before it registers, it writes the marker `/out/.roots-local/binfmt-added-<arch>` with that name. A run killed with no chance to clean up (`docker kill`, a host crash, a redeploy that recreates the container) leaves the marker and the registration; the next start removes the registration the marker names, then the marker. A marker that names anything but a `roots-local-qemu-*` entry is dropped without touching that entry.

### Limits

An emulated build can keep every CPU busy for many minutes, and the same host serves the machines that boot from it. So the build is held to a share of the host by default, which fits any host without a number chosen for one machine:

| | Default | Override |
|---|---|---|
| CPU | half of the CPUs the container may use (`nproc`), e.g. 2 of 4 | `ROOTS_LOCAL_CPUS` |
| Memory | half of the host's memory (`MemTotal`), e.g. 2 GiB of 4 GiB | `ROOTS_LOCAL_MEMORY` |
| Swap | as much again as the memory limit, as with Docker's `--memory` | none |

How: Compose's `cpus` and `mem_limit` take fixed numbers only and cannot say "half of this host", so the image works out the share when it starts. A container in its own cgroup namespace cannot change the limits of its own cgroup (the kernel's `nsdelegate` rule: those files belong to the parent), but it may make and limit cgroups below it. The image therefore moves all its processes into `<its cgroup>/roots-local`, enables the `cpu` and `memory` controllers for it and sets `cpu.max` and `memory.max` there; everything the build starts stays in it. A limit in the container's own options (`cpus`, `mem_limit`, `--cpus`, `--memory`) still applies above it, so the lower of the two wins, and the log says so. A build that exceeds the memory limit is stopped by the kernel inside that cgroup, and the root fails; the rest of the run goes on.

The **CPU weight** (which of two busy containers gets the CPU) belongs to the container's cgroup for the same reason, so it is a container option: a low `cpu_shares` (Compose; `--cpu-shares` for `docker run`), e.g. `cpu_shares: 128` against the default 1024, lets every other service win whenever both want the CPU. Like the limits it is relative and fits any host. Disk I/O is not limited.

Without cgroup v2, or not privileged, the image cannot make the cgroup: it then runs the build at a lower priority (`nice 10`) only and says so in the log and in its records; give the container limits of its own then.

### Records

`/out/build-info/roots-local/build.json` (written when the image is built: the versions of QEMU, debootstrap and `ubuntu-keyring`, the fingerprints of the Raspberry Pi keys, and each recipe's id) and `settings.json` (this run's settings; the `effect` of `ROOTS_LOCAL_CPUS` and `ROOTS_LOCAL_MEMORY` gives the limit that was set, or why none was; that of a version setting the directory it builds, `not built` when its recipe is not listed, or the error), at every start, also when `ROOTS_LOCAL` is empty. Each root also has its own record, `/etc/pxe-root-build`.

Example service (Docker Compose):

```yaml
  roots-local:
    image: ghcr.io/vholck/pxe-builds/roots-local:latest
    restart: "no"
    privileged: true
    cpu_shares: 128
    stop_grace_period: 2m   # a stop removes the partial root before the container exits
    environment:
      ROOTS_LOCAL: "raspios ubuntu-rpi"
      ROOT_RASPIOS_VERSION: "2026-12-18"
      ROOT_UBUNTU_RPI_VERSION: "26.04.1"
      ROOT_ACTIVATE: "1"
      PUID: "500"
      PGID: "500"
    volumes:
      - ./nfs:/out
      - /dev:/dev
```

## Personal settings at boot

The published roots hold no key and no password; the boot script hands them in.

- **SSH key**: the systemd credential `ssh.authorized_keys.root` on the kernel command line. systemd 252 and later (Debian 13 has 257) writes it to root's `authorized_keys` when that file is missing:

  ```
  systemd.set_credential=ssh.authorized_keys.root:ssh-ed25519 AAAA... me@host
  ```

- **Console login**: off. Root has no password, so the login prompt on the display and the serial console admits no one. A password hash on the kernel command line would be readable by every local user (`/proc/cmdline`); if you need a console password, build your own root with `ROOT_PASSWORD_HASH` (below).

## SSH host keys

The roots hold **no SSH host keys**: every machine makes its own when it boots, so no two machines present the same key and nobody who has the root (a published one can be downloaded by anyone) has a machine's private key.

The distribution's own `sshd-keygen.service` (Debian, Ubuntu; it runs `ssh-keygen -A` before `ssh.service`) makes them. That unit runs only on systemd's "first boot", which a root with an empty `/etc/machine-id` never has, so each root carries a drop-in, `/etc/systemd/system/sshd-keygen.service.d/every-boot.conf`:

```
[Unit]
ConditionFirstBoot=
ConditionPathIsReadWrite=/etc/ssh
ConditionPathIsSymbolicLink=!/etc/ssh
```

The empty line resets all of the unit's conditions; the other two are the unit's own, stated again. `ssh-keygen -A` makes only the keys that are missing. The first boot is not forced (`/etc/machine-id` stays empty): that would also run `systemd-firstboot` and apply the unit presets at every boot of a shared root. A recipe whose system lacks that unit has `ssh.service` run `ssh-keygen -A` before its `sshd -t` instead (`/etc/systemd/system/ssh.service.d/hostkeys.conf`).

What this means for the machines:

- **Shared root** (`overlayroot=tmpfs`): the keys are made in the RAM layer, so the machine presents **a new host key at every boot**. An SSH client that has seen the machine before warns ("REMOTE HOST IDENTIFICATION HAS CHANGED") and refuses until the old key is removed from its `known_hosts` (`ssh-keygen -R <host>`). For machines you connect to often, give them a root of their own, or tell the client not to store or check keys for them, knowing that this also accepts any impostor: `ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null`.
- **A machine's own root** (a copy or a layered root made by the nfs image's `nfs-root create`, or an iSCSI disk): the keys are made at its first boot and kept; later boots make none.
- Generating the keys takes a moment at boot (RSA 3072, ECDSA and Ed25519; under a second on a PC, longer on a Raspberry Pi 3).

**Earlier releases carried host keys, and were deleted for it.** Every `root-debian-*` release built before this change (tags up to `20261221-fc119b2`) contained the private host keys `/etc/ssh/ssh_host_*_key` made at its build, and so do roots built by the local build image before it. Those releases and their tags were deleted from this repository on 2026-12-23, ahead of the retention rule above, so a pin on one of them no longer downloads: pin `20261221-9efd7de` or later. The keys stay public all the same: anyone could download them while the releases were up. A copy that is already staged on an NFS host is not removed by this and still holds them: a machine that boots it presents a key others hold, so move it to a newer root and prune the old one (`nfs-root prune`). Clients that stored one of those keys can mark it as revoked in `known_hosts` (`@revoked * <key>`).

## Building a root by hand

On any Linux host with Docker, as root (the root's files must belong to root):

```sh
sudo DEBIAN_ARCH=arm64 DEBIAN_KERNEL=backports sh get-debian-root.sh /srv/nfs/ro/debian-arm64-mine
sudo DEBIAN_ARCH=amd64 sh get-debian-root.sh /srv/nfs/ro/debian-amd64-mine
```

It creates exactly the directory given (it must not exist; it is built in `<dir>.partial` and renamed) and writes the package list to `<dir>.packages` next to it.

Build the two architectures one after the other on a host whose Docker uses the classic image store (`docker info` shows `Storage Driver: overlay2`): that store holds the pinned Debian image for one architecture at a time, so the script removes the other architecture's image first, which fails while a build is using it. The containerd image store (`driver-type: io.containerd.snapshotter.v1`) holds both.

| Variable | Default | Meaning |
|---|---|---|
| `DEBIAN_SUITE` | `trixie` | Debian release |
| `DEBIAN_ARCH` | `amd64` | `amd64` or `arm64`. Another architecture than the host's is installed under QEMU (registered for the duration of the script with `tonistiigi/binfmt`), much slower |
| `DEBIAN_KERNEL` | `suite` | `backports`: the kernel from `<suite>-backports` (needed on a Raspberry Pi) |
| `ROOT_PASSWORD_HASH` | empty | A hash from `openssl passwd -6`: root gets this password for the console login. SSH stays key-only |
| `SSH_KEY_FILE` | empty | A public key file written to `/root/.ssh/authorized_keys`. For a root of your own; a root with a key fails `check-root.sh` |
