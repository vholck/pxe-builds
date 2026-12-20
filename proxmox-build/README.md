# proxmox-build

Network installation of [Proxmox VE](https://www.proxmox.com/en/proxmox-virtual-environment) (x86-64): one image with two modes.

- **stage** downloads a pinned Proxmox VE ISO, checks it, and prepares it for network boot with Proxmox's own `proxmox-auto-install-assistant prepare-iso --pxe` (official since PVE 8.2): the kernel, the installer's initrd, and the ISO with your answer URL inside. Put the result where an HTTP server serves it (for example Matchbox's `assets/`) and boot it with iPXE.
- **answer** is the answer server for the automated installer. The installer POSTs a description of the machine (MAC addresses, DMI serial and UUID) to the answer URL; the server answers with that machine's answer file (TOML). [Matchbox](https://matchbox.psdn.io) serves GET requests only, so it cannot be the answer URL.

Image: `ghcr.io/vholck/pxe-builds/proxmox` (tags: the commit SHA and `latest`). Built by [build-proxmox.yml](../.github/workflows/build-proxmox.yml); by hand, from the top of the repository (the base image, `IMAGE_DEBIAN_TRIXIE`, comes from [build.env](../build.env)): `set -a; . ./build.env; set +a; . build-info/settings.sh`, then `docker build $(settings_args proxmox-build/Dockerfile | sed 's/^/--build-arg /') --build-context build-info=build-info -t local/pxe-proxmox proxmox-build`. It is Debian 13 with `proxmox-auto-install-assistant` and `xorriso` from Proxmox's `pve-no-subscription` repository (the archive key is checked against the sha256 Proxmox publishes) and Python for the answer server.

Proxmox publishes no network-bootable arm64 installer for the Raspberry Pi; this is for x86-64 machines, BIOS and UEFI.

To run Proxmox VE from an iSCSI disk instead of installing it onto a local one, use the base disk of [iscsi-build](../iscsi-build/README.md#proxmox-ve-on-an-iscsi-disk-get-proxmox-iscsi-disk.sh): the installer finds no hard disk when iPXE has attached an iSCSI disk (`sanhook`).

## Stage mode

`PROXMOX_MODE=stage`. Runs once and exits (0 also when nothing is pinned).

| Variable | Default | Meaning |
|---|---|---|
| `PROXMOX_ISO` | empty | ISO file name on Proxmox's download server, e.g. `proxmox-ve_9.3-1.iso`. Empty: nothing is done. |
| `PROXMOX_ISO_SHA256` | none | Its sha256, from `https://download.proxmox.com/iso/SHA256SUMS`. Required with `PROXMOX_ISO`. |
| `PROXMOX_ISO_URL_BASE` | `https://download.proxmox.com/iso` | Where the ISO is downloaded from (a mirror or a local server). |
| `PROXMOX_ANSWER_URL` | `http://<PXE_LAN_IP>:<PROXMOX_ANSWER_PORT>/answer` | The answer URL built into the prepared ISO. |
| `PXE_LAN_IP` | none | Address of the answer server, for the default URL. |
| `PROXMOX_ANSWER_PORT` | `8081` | Its port, for the default URL. |
| `PROXMOX_ANSWER_CERT_FINGERPRINT` | empty | SHA256 fingerprint of the answer server's certificate, for an `https` URL with a self-signed certificate. |
| `PUID`, `PGID` | `500` | Owner of the files written. |

Mount the HTTP server's directory at `/out`. Result:

| Path under `/out/proxmox/` | What |
|---|---|
| `<name>/vmlinuz` | the installer's kernel |
| `<name>/initrd.img` | the installer's initrd (gzip, about 115 MB) |
| `<name>/proxmox.iso` | the prepared ISO (answer URL inside, `/boot` removed; about 1.7 GB) |
| `<name>/boot.ipxe` | the iPXE script `prepare-iso` writes (a menu with the automated, graphical and text installers), its ISO line changed to `proxmox.iso`; it loads the files relative to its own URL |
| `<name>/.complete` | marker: written last, holds the ISO's sha256 and the answer URL |
| `current` | symlink to the `<name>` of `PROXMOX_ISO`, replaced atomically |

`<name>` is the ISO's name without `.iso`. A run with the same ISO and answer URL changes nothing. A changed answer URL prepares the ISO again (it is downloaded again: the original is not kept). After `current` points to a new version, the other versions this mode made (those with a `.complete` marker) are deleted; nothing else under `/out/proxmox/` is touched. Space needed while it runs: twice the ISO's size plus 10 % (about 3.8 GB for 9.3-1); it checks this before the download. It needs no privileges, loop devices or root on the host: `prepare-iso` works on the files with `xorriso`.

### Booting it with iPXE

What the machine needs: the kernel, the initrd, and the ISO as the file `/proxmox.iso` in the initramfs, and enough RAM to hold the ISO besides the installer: 8 GB worked in an x86-64 VM under BIOS and UEFI (9.3-1); 6 GB failed under UEFI ("Initramfs unpacking failed: write error", then the installer cannot mount its system).

```
kernel http://<server>/proxmox/current/vmlinuz ramdisk_size=16777216 rw quiet initrd=initrd.img splash=silent proxmox-start-auto-installer
initrd http://<server>/proxmox/current/initrd.img
initrd http://<server>/proxmox/current/proxmox.iso /proxmox.iso
boot
```

These are the arguments of the automated entry of Proxmox's own `boot.ipxe`. The ISO must reach the kernel as `/proxmox.iso` (the name after the URL). Tested with iPXE 2.0 under BIOS and UEFI; under UEFI the kernel found the ISO with and without `initrd=initrd.img`. A Matchbox profile with these lines: `kernel`, its arguments, and two `initrd` entries, the second one ending in ` /proxmox.iso`.

## Answer mode

`PROXMOX_MODE=answer`. A long-running HTTP server.

| Variable | Default | Meaning |
|---|---|---|
| `PROXMOX_ENABLED` | `0` | `1` starts the server. Any other value only prepares the answer directory and sleeps. |
| `PROXMOX_ANSWER_DIR` | `/answers` | Directory with the answer files. Made at start, given to `PUID:PGID` when Docker created it as root. |
| `PROXMOX_ANSWER_PORT` | `8081` | Port. |
| `PROXMOX_ANSWER_LOG` | `1` | `1` logs each request and the file served; `2` also the request body; `0` only errors. |
| `PUID`, `PGID` | `500` | Owner of the directories and files it makes (the answer directory, `installed/`). |

Every path answers the installer's POST (the stage mode's default URL ends in `/answer`), except paths that end in `/installed` (below). A GET answers with one line, for a health check.

Which file a machine gets, the first that exists:

1. `<mac>.toml` for each MAC address in the request, lower case with hyphens: `02-00-00-00-00-01.toml`
2. `<uuid>.toml`, the DMI system UUID in lower case
3. `<serial>.toml`, the DMI system serial number as sent (only when it holds nothing but letters, digits, `.`, `_` and `-`)
4. `default.toml`

Otherwise it answers 404 and the installer stops with that message. Placeholder values that firmware puts into DMI fields (`Default string`, `To be filled by O.E.M.`, all-zero UUIDs and the like) are ignored. MAC addresses are taken from every string in the request that looks like one, so the match does not depend on the field names of one installer version. Files are read at each request: edit them without a restart. The file is sent unchanged as `application/toml`; the installer checks it, and unknown keys stop the installation.

### Guard against a second installation

The installer erases the disk. A machine that boots from the network again after the installation, and still gets the installer, would install again. To prevent that, set the webhook in the answer file:

```toml
[post-installation-webhook]
url = "http://<answer server>:8081/installed"
```

After a successful installation the installer posts its report there, and the server writes `installed/<mac>` (time and host name) in the answer directory for each MAC address of the machine. From then on that machine's answer requests get 409 with a message, and the installer stops before it touches the disk, until you delete `installed/<mac>`.

### Answer files

The format is Proxmox's ([Automated Installation](https://pve.proxmox.com/wiki/Automated_Installation)). Required: `[global]` with `keyboard`, `country`, `fqdn`, `mailto`, `timezone` and `root-password` or `root-password-hashed`; `[network]`; `[disk-setup]`. Keys are kebab-case (since PVE 8.4; the old snake_case is deprecated in 9.0). Check a file with the image's assistant:

```sh
docker run --rm -v "$PWD":/a:ro --entrypoint proxmox-auto-install-assistant ghcr.io/vholck/pxe-builds/proxmox validate-answer /a/<file>.toml
```

Give each machine a fixed `fqdn`: `fqdn.source = "from-dhcp"` needs a host name from the DHCP server, which a ProxyDHCP setup does not send. An example: [examples/proxmox/answer.toml](../examples/proxmox/answer.toml).

## Records

Each mode writes two files about itself: `build.json` (what the image was built from, with versions: the components that mode uses) and `settings.json` (the settings of this run, each beside the image's default). The format is in [Build and settings records](../README.md#build-and-settings-records). Mode 644, owner `PUID:PGID`; a failure to write them is logged and ignored.

| Mode | Directory | Written | `build.json` lists |
|---|---|---|---|
| stage | `build-info/proxmox-stage/` at the top of `/out` | at each run, after the settings are checked and before the download; also when `PROXMOX_ISO` is empty | `proxmox-auto-install-assistant`, `xorriso` |
| answer | `build-info/proxmox-answer/` in `PROXMOX_ANSWER_DIR` | at each start, also while `PROXMOX_ENABLED` is not `1` | `python3` |

Stage mode's directory is below the HTTP server's directory, so the HTTP server serves the two files too. The answer server never serves them: it only sends `.toml` files.

| Setting | Mode | Recorded as |
|---|---|---|
| `PROXMOX_ISO` | stage | value |
| `PROXMOX_ISO_SHA256` | stage | value |
| `PROXMOX_ISO_URL_BASE` | stage | value (without a trailing `/`) |
| `PROXMOX_ANSWER_URL` | stage | value, with the URL the installer asks when it is not set |
| `PXE_LAN_IP` | stage | value, with whether it is used |
| `PROXMOX_ANSWER_PORT` | stage | value, with whether it is used |
| `PROXMOX_ANSWER_CERT_FINGERPRINT` | stage | value (a fingerprint is not secret) |
| `PROXMOX_ENABLED` | answer | value, with whether the server runs |
| `PROXMOX_ANSWER_DIR` | answer | value |
| `PROXMOX_ANSWER_PORT` | answer | value |
| `PROXMOX_ANSWER_LOG` | answer | value, with what is logged |
| `PUID`, `PGID` | stage and answer | value |

None of them is a secret.

## Compose

Both modes in [examples/compose/docker-compose.yml](../examples/compose/docker-compose.yml) (services `proxmox-stage` and `proxmox-answer`).
