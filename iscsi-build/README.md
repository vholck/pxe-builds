# iscsi-build

An iSCSI target for machines that boot from a network disk: one disk file per machine, served over iSCSI from a host directory. It runs [tgt](https://github.com/fujita/tgt), a user-space target, so the host needs no kernel iSCSI target (LIO) or module, and the container is not privileged. The image also has `iscsi-disk`, a tool that makes, copies and deletes the disks.

Image: `ghcr.io/vholck/pxe-builds/iscsi` (tags: the commit SHA and `latest`). Built by [build-iscsi.yml](../.github/workflows/build-iscsi.yml); by hand, from the top of the repository (the base image, `IMAGE_DEBIAN_TRIXIE`, comes from [build.env](../build.env)): `set -a; . ./build.env; set +a; . build-info/settings.sh`, then `docker build $(settings_args iscsi-build/Dockerfile | sed 's/^/--build-arg /') --build-context build-info=build-info -t local/pxe-iscsi iscsi-build`.

## Disks and targets

The directory mounted at `/srv/iscsi` holds:

| Path | What |
|---|---|
| `base/<name>.raw` | Installed systems that machine disks are copied from. Not served. |
| `disks/<name>.raw` | One disk per machine, served as the target `<ISCSI_IQN>:<name>`, the disk at LUN 1. |

Disk files are raw and sparse: a disk uses on the host only what was written to it. Blocks the machine discards (TRIM, `fstrim`) become holes in the file again.

LUN 0 is tgt's controller, so the disk is at LUN 1. iPXE boots a disk with:

```
sanboot iscsi:<server>:::1:<ISCSI_IQN>:<name>
```

Targets exist only in the running tgtd: the entrypoint publishes every disk in `disks/` again at each start, and `iscsi-disk` publishes a disk when it makes one. Each target has a SCSI serial number and device ID derived from the disk's name, so a disk looks the same to its machine after every restart.

## Running it

The entrypoint (`start.sh`) does this at every start:

1. Creates `/srv/iscsi`, `base/` and `disks/` if they are missing. A directory owned by root (Docker creates a missing bind-mount source as root) is given to `PUID:PGID`. This also happens while the target is off, so disks can be put in place first.
2. If `ISCSI_ENABLED` is not `1`, it logs that and sleeps; no target runs.
3. Starts `tgtd` in the foreground (logs go to the container's output), on port 3260 of every address the container has.
4. Publishes every disk with `iscsi-disk publish-all`. A disk whose file name is not a valid name (see below) is skipped with a message.

On `docker stop` it does what upstream's `tgtd.service` does: system offline, every target offline, targets deleted (open sessions are closed), then tgtd ends. If tgtd has not ended after 5 seconds it is killed. (tgtd ignores SIGTERM, so a plain stop would wait Docker's 10 seconds and kill it.)

The container exits with status 1 when it has no network interface other than `lo`. This is for running it in another container's network namespace (`network_mode: service:<name>` or `--network container:<name>`): when that container is restarted, it gets a new namespace, and this one is left with only `lo`. With a restart policy, Docker then starts it again in the new namespace.

### Environment

| Variable | Default | Required | Meaning |
|---|---|---|---|
| `ISCSI_ENABLED` | `0` | yes, set `1` | `1` starts the target. Any other value only prepares the directories and sleeps. |
| `ISCSI_CLIENTS` | `LAN_SUBNET` | no | Who may connect: IPv4 or IPv6 addresses or networks (e.g. `192.0.2.0/24`), comma-separated. Host names are not accepted. A target is not shown to other initiators, and their login fails. |
| `LAN_SUBNET` | none | yes, unless `ISCSI_CLIENTS` is set | Your network in CIDR notation (e.g. `192.0.2.0/24`), used as the client list when `ISCSI_CLIENTS` is empty. The container stops with an error when neither is set. |
| `ISCSI_IQN` | `iqn.2026-11.pxe.stack` | no | First part of every target name: `<ISCSI_IQN>:<disk name>`. Converted to lower case. |
| `PUID` | `500` | no | Owner (user id) given to root-owned data directories at start, and to disk and base files that `iscsi-disk` writes. |
| `PGID` | `500` | no | Group id for the same. |

There is no CHAP: access is limited by address only.

### Mounts

| Container path | What goes there |
|---|---|
| `/srv/iscsi` | A host directory you mount. Holds `base/` and `disks/`. |

### Ports

| Port | Service |
|---|---|
| 3260/tcp | iSCSI |

### Capabilities

None. The container runs unprivileged without added capabilities. At start tgtd logs that it cannot set its OOM score and open-file limit and that RDMA (iSER) is missing; that does not affect iSCSI over TCP.

### Example

Compose:

```yaml
services:
  iscsi:
    image: ghcr.io/vholck/pxe-builds/iscsi:latest
    restart: unless-stopped
    init: true
    ports:
      - "3260:3260"
    environment:
      ISCSI_ENABLED: "1"
      ISCSI_CLIENTS: 192.0.2.0/24
      ISCSI_IQN: iqn.2026-11.example.boot
      PUID: "1000"
      PGID: "1000"
    volumes:
      - /path/to/iscsi-data:/srv/iscsi
```

`docker run`:

```sh
docker run -d --name iscsi --restart unless-stopped --init -p 3260:3260 \
  -e ISCSI_ENABLED=1 -e ISCSI_CLIENTS=192.0.2.0/24 \
  -v /path/to/iscsi-data:/srv/iscsi \
  ghcr.io/vholck/pxe-builds/iscsi:latest
```

The client list is checked against the address the initiator connects from, as tgtd sees it.

## iscsi-disk: one disk per machine

`iscsi-disk` runs inside the container:

```sh
docker exec <container> iscsi-disk <command> ...
```

| Command | What it does |
|---|---|
| `list` | Lists the bases and the disks: size (apparent and used on the host), target name, connected machines. |
| `list --json` | The same as one JSON object (see [Status file](#status-file-statusjson)). |
| `new <name> <size>` | Makes an empty sparse disk (e.g. `20G`), for an OS's own installer, and publishes it. |
| `copy <base> <name>` | Copies `base/<base>.raw` to the disk `<name>` and publishes it. Fails if the disk exists. |
| `reset <base> <name>` | Deletes the disk `<name>` and copies it again from `<base>`. |
| `delete [-f] <name>` | Deletes the disk `<name>`. |
| `save <name> <base>` | Copies the disk `<name>` to `base/<base>.raw` as a new base. Fails if the base exists. |

A typical cycle: boot a machine from its own disk, install and set up what you want, power it off, `save` it as a new base.

- **Names:** lower-case letters, digits, `.` and `-` (iSCSI names have no capitals or `_`), not starting with `.` or `-`. A name that contains the machine's MAC address, such as `debian-02-00-00-00-00-01`, lets one iPXE script serve every machine (see the examples).
- **Copies** share their blocks with the base when the host file system has reflinks, and are full copies of the sparse file otherwise; see [Copies that share the base](#copies-that-share-the-base-reflinks).
- **Identity:** a copy keeps the base's machine ID, SSH host keys and iSCSI initiator name if the base has them. Before `save`, clear them on the machine if copies should get their own (e.g. `truncate -s 0 /etc/machine-id; rm /etc/ssh/ssh_host_*; echo GenerateName=yes > /etc/iscsi/initiatorname.iscsi`, the last one on a machine with open-iscsi whose disk was made by one of the scripts below), then power it off.
- **Disks in use:** `reset`, `delete` and `save` refuse while a machine is connected to the disk. A machine that was switched off never logs out, so the target counts it as connected until its pings go unanswered: tgt pings every 15 seconds and closes the connection after 4 missed pings. The commands wait up to 80 seconds for the connection to go before they refuse.
- **`delete -f`** does not wait: it closes the connection, and a machine that is still running loses its disk. Such a machine keeps trying to get its disk back, and a new disk made under the same name while it runs is taken over and damaged. That is why `reset` has no `-f`.
- Changing commands run one at a time (a lock file).

The entrypoint also uses `iscsi-disk publish-all` and `iscsi-disk write-status`; they are not meant to be run by hand.

## Status file: status.json

The container keeps the output of `iscsi-disk list --json` in `status.json` at the top of the directory mounted at `/srv/iscsi`, for monitoring and web pages that read the directory without running commands in the container. It is written at start, every 30 seconds while tgtd runs (once while `ISCSI_ENABLED` is not `1`), and after every `iscsi-disk` command that changes disks, also one that failed halfway. Each write goes to a temporary file in the same directory that is then renamed, so a reader never sees half a file; mode 644, owner `PUID:PGID`. A failure to write it is ignored: it never stops or holds up the target.

```json
{"updated": "2026-12-01T10:00:00Z",
 "bases": [{"name": "debian-13", "size": 21474836480, "used": 1932735283}],
 "disks": [{"name": "debian-02-00-00-00-00-01", "size": 21474836480, "used": 2147483648,
            "target": "iqn.2026-11.pxe.stack:debian-02-00-00-00-00-01",
            "connected": [{"initiator": "iqn.1993-08.org.debian:01:0123456789ab", "ip": "192.0.2.50"}]},
           {"name": "test", "size": 10737418240, "used": 0, "target": null, "connected": []}]}
```

| Field | Meaning |
|---|---|
| `updated` | When the file was written (UTC). |
| `bases[].name`, `disks[].name` | The file name without `.raw`. |
| `size` | Apparent size of the file in bytes (the disk size the machine sees). |
| `used` | Bytes the sparse file uses on the host (`du`; shared reflink blocks are counted for every file that has them). |
| `disks[].target` | The iSCSI target name; `null` if the disk is not published or tgtd is not running. |
| `disks[].connected` | The machines logged in to the target: initiator name and address. A machine that was switched off stays here until tgt drops its connection (up to 75 s). |

Names made by `iscsi-disk` need no escaping; in a name made by hand, control characters are written as `?`.

## Records

At every start, also while `ISCSI_ENABLED` is not `1`, the container writes `build-info/iscsi/build.json` (what the image was built from: tgt and its version) and `build-info/iscsi/settings.json` (the settings of this start, each beside the image's default) at the top of the directory mounted at `/srv/iscsi`; mode 644, owner `PUID:PGID`. The format is in [Build and settings records](../README.md#build-and-settings-records). A failure to write them is logged and ignored.

| Setting | Recorded as |
|---|---|
| `ISCSI_ENABLED` | value, with whether the target runs |
| `ISCSI_CLIENTS` | value, with who may connect |
| `LAN_SUBNET` | value, with whether it is used as the client list |
| `ISCSI_IQN` | value, with the lower-case target name when it differs |
| `PUID`, `PGID` | value |

None of them is a secret.

## Copies that share the base (reflinks)

`copy`, `reset` and `save` copy with `cp --sparse=always --reflink=auto`. What that gives depends on the file system of the host directory mounted at `/srv/iscsi`:

| Host file system | A copy | Space |
|---|---|---|
| XFS (with `reflink=1`, the default of `mkfs.xfs` since xfsprogs 5.1), Btrfs | Instant, whatever the size of the base | The copy shares every block with the base. A block takes space of its own when the machine first writes to it; the base and the other copies never see the change. |
| ext4 and others without reflinks | As long as it takes to write the base's data | Every copy holds the base's data again (holes stay holes). |

This is how many machines run from one installed system without a full copy each: copy-on-write below the disk files, done by the file system. tgt serves plain files and does not know about it, and the container stays unprivileged. Nothing is set in the image; `cp` shares blocks where it can and copies where it cannot.

To use it:

- `base/` and `disks/` must be on one file system; blocks are not shared across a mount point. Mounting one host directory at `/srv/iscsi`, as in the example, does that.
- If the host's data is on ext4, put only this directory on XFS or Btrfs: a partition or logical volume of its own, or a file used as a loop device:

  ```sh
  truncate -s 200G /var/lib/iscsi.img       # sparse: grows as disks are written
  mkfs.xfs /var/lib/iscsi.img
  mount -o loop /var/lib/iscsi.img /srv/pxe/iscsi
  ```

  Add it to `/etc/fstab` (or a mount unit) so it is there before the container starts. Move existing `base/` and `disks/` in with `cp -a --sparse=always`; copies made before the move stay full copies until they are `reset`.
- Check: `xfs_info <directory>` shows `reflink=1`; after `iscsi-disk copy` the used space of the file system (`df`) has not grown.
- `iscsi-disk list` and `du` count shared blocks once for every file that has them, so their sum is more than what is used. `df` on the directory shows the real figure.
- Deleting or replacing a base does not affect its copies: each keeps the blocks it refers to.

Tested with coreutils 9.11 on XFS, Btrfs and ext4 (a 2 GB sparse file with 120 MB written): on XFS and Btrfs the copy took under 0.01 s and used no new space, and 20 MB written to the copy used 20 MB and left the base unchanged; on ext4 the copy used 120 MB.

## Making a base disk: get-debian-iscsi-disk.sh

[get-debian-iscsi-disk.sh](get-debian-iscsi-disk.sh) is not in the image: it is a script you run on the Docker host (it needs only Docker). It prepares Debian 13 as a base disk for x86-64 machines (UEFI and BIOS) that boot from iSCSI:

```sh
sh get-debian-iscsi-disk.sh <data dir> <ssh public key file> [name]
```

`<data dir>` is the parent of the host directory mounted at `/srv/iscsi`: the script writes `<data dir>/iscsi/base/<name>.raw` (default name `debian`). So if you mount `/path/to/data/iscsi` at `/srv/iscsi`, give it `/path/to/data`. It fails if the base exists.

It downloads Debian's generic cloud image (`debian-13-generic-amd64` from cloud.debian.org, checked against the published `SHA512SUMS`), grows it to `DISK_SIZE`, and changes it in a privileged helper container (it loop-mounts the image):

- open-iscsi in the initramfs takes over the connection iPXE made, from the firmware table iPXE leaves (iBFT). The initramfs does no DHCP of its own; it keeps the address iPXE got.
- systemd-networkd keeps that address and renews it by DHCP with the MAC address as client ID, as iPXE did. The boot waits for one network link, not all.
- cloud-init is off.
- SSH for root with your key only. Host keys and the machine ID are made at the first boot, so every copy gets its own. The keys come from Debian's `sshd-keygen.service`, which runs only on systemd's first boot; a drop-in (`sshd-keygen.service.d/every-boot.conf`: `ConditionFirstBoot=` empty, which resets the unit's conditions, and Debian's other two restated, `ConditionPathIsReadWrite=/etc/ssh` and `ConditionPathIsSymbolicLink=!/etc/ssh`) lets it make missing keys at every boot.
- The machine's iSCSI initiator name (`/etc/iscsi/initiatorname.iscsi`) is made at the first boot by `iscsi-initiatorname.service`, which runs before every start of iscsid ([below](#the-initiator-name-and-a-network-break)).
- No fixed hostname: the initramfs names the machine after its disk (the part of the target name after the last `:`). A name set in the machine (`hostnamectl set-hostname`) wins.

| Variable | Default | Meaning |
|---|---|---|
| `DISK_SIZE` | `4G` | Size of the base disk; the root partition and file system fill it. |
| `ROOT_PASSWORD_HASH` | _(empty)_ | Optional password for root on the console, as a hash from `openssl passwd -6`. SSH stays key-only. |

Then make a machine's disk from it, e.g. `docker exec <container> iscsi-disk copy debian debian-02-00-00-00-00-01`.

### The initiator name, and a network break

iscsid is the daemon that connects the root disk again after the network was away. It does not start without a valid name in `/etc/iscsi/initiatorname.iscsi`. open-iscsi's own start script writes that file at the first boot without making sure that it reaches the disk, and never repairs it: after a power loss in the first seconds the name could be missing (zero bytes in its place), and iscsid failed at that and every later boot. The disks made here have `iscsi-initiatorname.service` instead: before each start of iscsid it checks the file, and when there is no whole `InitiatorName=` line it makes a new name, on the disk before it takes the file's place. A name you set yourself is kept: write it as `InitiatorName=<name>` in ASCII with nothing after it (iscsid would take a comment there as part of the name). Blanks around the `=` are taken out.

The name is random (`iqn.1993-08.org.debian:01:...`, open-iscsi's own form) and stays in the disk. The root disk does not depend on it: its connection has the name from the boot (iPXE's on x86, `iscsi_initiator=` on a Raspberry Pi), and iscsid uses that one again when it reconnects. This image's target checks addresses, not names. Only a target that you connect to from within the machine sees the name of the file.

Tested 2026-12-23 in x86-64 VMs (QEMU/KVM, UEFI) with the Debian and the Proxmox VE disk: 80 first boots stopped hard, from 2 seconds after the kernel started to 14 seconds after the first login; iscsid ran at both following boots each time (without the service it failed for good in 4 of 60). Damaged name files put into a disk were made anew at the next boot. Not tested: the Raspberry Pi OS disk, which has the same service, and a real power cut.

What a network break does to the running machine (measured on the Debian disk, connection cut between machine and target):

| Break | iscsid runs | iscsid does not run |
|---|---|---|
| 30 s | Reads and writes wait about 30 s, iscsid reconnects, the machine goes on | Nothing reconnects: some two minutes after the network is back the kernel gives up on the disk; restart the machine |
| 150 s | The disk fails after about 2 minutes. iscsid still reconnects when the network is back, but the system has lost writes by then and does not work any more; restart the machine | The disk fails and nothing reconnects; restart the machine |

The limit is open-iscsi's `replacement_timeout` of 120 s (`/sys/class/iscsi_session/session*/recovery_tmo`): that long after the loss is noticed, the kernel gives up on the disk and its reads and writes fail.

A disk made before this service existed: when `systemctl status iscsid` says that the file "does not contain a valid InitiatorName", run `echo "InitiatorName=$(iscsi-iname -p iqn.1993-08.org.debian:01)" > /etc/iscsi/initiatorname.iscsi; sync; systemctl restart iscsid` in the machine.

## A Raspberry Pi 5 on an iSCSI disk: get-raspios-iscsi-disk.sh

[get-raspios-iscsi-disk.sh](get-raspios-iscsi-disk.sh) prepares Raspberry Pi OS Lite (64-bit, trixie) as a base disk for a Raspberry Pi 5:

```sh
sh get-raspios-iscsi-disk.sh <data dir> <ssh public key file> [name]
```

It writes `<data dir>/iscsi/base/<name>.raw` (default `raspios`, `DISK_SIZE` default `8G`) and the boot files `<data dir>/matchbox/assets/raspios-iscsi/<name>/`: `kernel_2712.img` and `initramfs_2712` for a Pi 5, `kernel8.img` and `initramfs8` for a Pi 4 or Pi 3. On an x86 host the package step runs under QEMU user emulation, which the script registers for its run (about 8 minutes).

A Pi cannot `sanboot`: U-Boot has no ACPI, so iPXE cannot describe the disk in an iBFT ("Could not describe SAN devices"), and Raspberry Pi's kernel has no `iscsi_ibft`. So the Pi boots the kernel and initramfs over HTTP and names its disk on the kernel command line, where open-iscsi's initramfs script reads it:

```
iscsi_initiator=iqn.2026-11.pxe.stack:client-<mac> iscsi_target_ip=<server> iscsi_target_port=3260
iscsi_target_name=iqn.2026-11.pxe.stack:raspios-<mac> root=PARTUUID=15c51005-02 rootwait
ip=<address>:<server>:<gateway>:<netmask>:::off:<dns> BOOTIF=01-<mac> systemd.hostname=raspios-<mac>
```

In iPXE that is `${ip}`, `${next-server}`, `${gateway}`, `${netmask}`, `${dns}` and `${mac:hexhyp}`: the address iPXE got is handed on, and the initramfs runs no DHCP of its own. A Pi 4 or Pi 3 (`kernel8.img`) also needs `8250.nr_uarts=1`: that kernel registers no 8250 serial port by itself (the Pi firmware adds the argument when it starts the kernel directly), and without it the Pi 4 has no serial console (`bcm2835-aux-uart ... unable to register 8250 port`). In the disk:

- open-iscsi in the initramfs; iscsid takes the session over after the start. Its initiator name file is made as on the Debian disk ([above](#the-initiator-name-and-a-network-break)).
- A fixed partition table identifier (`DISK_ID`, default `0x15c51005`), so `root=PARTUUID=15c51005-02` finds the disk and never an SD card or USB stick flashed from the stock image.
- systemd-networkd keeps the address and renews it with the MAC address as client ID; NetworkManager is left for Wi-Fi; `systemd-network-generator` is off (it would give every port the `ip=` address).
- The kernel packages are held: the Pi runs the kernel served over HTTP, and an update inside the disk would leave it without matching modules. Update by making the base again.
- SSH for root with your key; host keys made at the first boot (Raspberry Pi OS does not make missing ones by itself, so a drop-in runs `ssh-keygen -A` before `sshd -t`); empty machine ID; no first-boot dialog; swap in zram only.

Then `docker exec <container> iscsi-disk copy raspios raspios-<mac>`.

Tested 2026-11-28 on a Raspberry Pi 5 (8 GB) under U-Boot: login prompt on the serial console after about 15 s of Linux, SSH, root on `sdb2` with transport `iscsi`, the session taken over by iscsid, one address (the one iPXE got, renewed by networkd), `running` with no failed units; a file written before a restart was there after it. On a Raspberry Pi 4 (8 GB) under U-Boot and under UEFI, 2026-11-29, with `kernel8.img`, `initramfs8` and `8250.nr_uarts=1`: the same results, console and login prompt on the serial port, 4 CPUs, picture on HDMI up to the login prompt with the KMS driver (`dtoverlay=vc4-kms-v3d-pi4`, set by [rpi-uboot-build](../rpi-uboot-build/); under UEFI the port's `upstream-pi4` overlay brings it). Not tested: Pi 3, the display on the Pi 5.

## Proxmox VE on an iSCSI disk: get-proxmox-iscsi-disk.sh

[get-proxmox-iscsi-disk.sh](get-proxmox-iscsi-disk.sh) prepares Proxmox VE 9 as a base disk for x86-64 machines (UEFI and BIOS) that run the hypervisor from an iSCSI disk: for a machine without a local disk, or to keep the hypervisor's system off it. It needs `get-debian-iscsi-disk.sh` next to it and only Docker on the host:

```sh
ROOT_PASSWORD_HASH=$(openssl passwd -6) sh get-proxmox-iscsi-disk.sh <data dir> <ssh public key file> [name]
```

It writes `<data dir>/iscsi/base/<name>.raw` (default `proxmox`). This is Proxmox's own way for Debian ("Install Proxmox VE on Debian 13 Trixie" in the Proxmox wiki): `get-debian-iscsi-disk.sh` makes the Debian 13 base disk, and the script adds Proxmox's archive key (checked against its published sha256), the `pve-no-subscription` repository, the Proxmox kernel instead of Debian's, `proxmox-ve`, postfix (local mail only), chrony and open-iscsi. Proxmox's own installer cannot be used here: with a disk attached by iPXE (`sanhook`), it finds no hard disk.

| Variable | Default | Meaning |
|---|---|---|
| `DISK_SIZE` | `32G` | Size of the disk (sparse). VMs, containers and ISOs on the storage `local` (`/var/lib/vz`) are on it too, unless the machine has a local disk or other storage. |
| `ROOT_PASSWORD_HASH` | _(empty)_ | Root's password, a hash from `openssl passwd -6`: for the web interface (`https://<machine>:8006`, realm "Linux PAM") and the console. Without it, log in with SSH and run `passwd` first. SSH stays key-only. |

The disk holds nothing of a node: no cluster database, certificates, SSH host keys, machine ID or hostname. Each copy becomes its own node at its first boot, named after its disk like the Debian disk (`proxmox-02-00-00-00-00-01`), with its own keys and certificates. The SSH host keys are made by the Debian base disk's `sshd-keygen.service` drop-in (above), before `ssh.service`; `pveproxy.service`, whose `pvecm updatecerts` reads the host key, wants `ssh.service` and starts after it. The base takes about 5.6 GB on the host; copies share its blocks where the host file system has reflinks.

**The network.** The root disk is reached through the network card, so the card must never lose its address. Proxmox's usual bridge, `vmbr0` in `/etc/network/interfaces` with the card as its port, does exactly that while ifupdown2 sets it up (at boot and at "Apply Configuration"), and the root disk goes with it. The disk therefore has:

- **`vmbr0` made in the initramfs**, once the root disk is mounted: a bridge with the card's MAC address; the card becomes its port and its address and routes move to `vmbr0` in one step. The iSCSI connection goes on through the bridge.
- **systemd-networkd** leaves that card alone (`Unmanaged=yes`, by its MAC address) and keeps `vmbr0`'s address, renewing the lease with the card's MAC address as client identity, as iPXE asked for it. These are runtime files the initramfs writes in `/run/systemd/network/`. With `Bridge=vmbr0` instead, networkd would take the card out of the bridge (it adds cards only to bridges of its own `.netdev` files), and the root disk would be lost about 45 seconds later. Other cards are plain DHCP cards.
- **`vmbr0` in `/etc/network/interfaces`**, checked at every boot and written with this machine's card when it differs, without `auto` and with method `manual`: Proxmox lists the bridge for VMs and containers, and ifupdown2 never sets it up or takes it down. Do not change `vmbr0` in the web interface or set it to autostart; a changed `vmbr0` stanza is replaced at the next boot. Other bridges, VLANs and bonds on other cards are made as usual.
- **`/etc/hosts`** gets the node's name and address at every boot, before `pve-cluster` starts: Proxmox needs the node name to resolve to the node's address.

**Your key, and a power loss in the first boot.** At its first boot Proxmox moves `/root/.ssh/authorized_keys` into its cluster database (`/etc/pve/priv/authorized_keys`), leaves a link and deletes the original, without making sure that the database has reached the disk. This is Proxmox's own behaviour, also after its own installer. If the power goes before the kernel has written it out, the link is there at the next boot and the keys are not: your key is refused, and without `ROOT_PASSWORD_HASH` there is no other way in. The node's own SSH key (`/root/.ssh/id_rsa`) can be lost in the same way. Without the additions below, the key was refused after 13 of 14 first boots whose virtual machine was stopped hard 10 to 30 seconds after the first SSH login, and after none of 12 stopped at 35 to 60 seconds. The disk therefore has two additions:

- **Your key is also in `/root/.ssh/authorized_keys2`**, which sshd reads by default and Proxmox does not touch. **To revoke that key, remove it in both files:** a key you remove only in Proxmox (`/etc/pve/priv/authorized_keys`) is still accepted from `authorized_keys2`. The second file also lets you in while `pve-cluster` is down and the link leads nowhere.
- **`pve-iscsi-sync.service`** writes the file systems of the cluster database and of `/root/.ssh` to the disk as soon as Proxmox has made its keys (`pvecm updatecerts`, run by `pveproxy.service`). It runs at every start of `pveproxy.service`, which does not wait for it.

The sync was done 3 to 5 seconds after the first SSH login in most first boots, 19 seconds in the slowest: the machine makes RSA keys on the way, which takes a random time. In 57 first boots stopped hard 1 to 30 seconds after the login nothing was lost for good. A power loss while Proxmox is making its keys and certificates, usually a second or two, can still empty the node's own SSH key files; your login then works through `authorized_keys2`, and the next boot makes the node's key anew.

If the node's own private key was left empty, the next boot removes the pair (`pve-iscsi-node.service`) and Proxmox makes a new one; if only the public key is empty, it is made again from the private one. A disk made from a base without these additions that refuses your key after its first boot needs a new copy: switch the machine off and run `docker exec <container> iscsi-disk reset proxmox <machine's disk>`. That deletes everything on the machine's disk, which on a node a minute old is nothing.

The repositories that need a subscription (`enterprise.proxmox.com`) are off, so `apt update` works without one. Updates come from `pve-no-subscription`, kernels included: update in the machine as on any Proxmox host.

Then make each machine's disk, e.g. `docker exec <container> iscsi-disk copy proxmox proxmox-02-00-00-00-00-01`, and boot it with [iscsi-disk.ipxe](examples/iscsi-disk.ipxe) and `set os proxmox` before it. The machine needs the RAM Proxmox needs (2 GB at least, plus the guests).

Tested 2026-12-03 in x86-64 VMs (QEMU/KVM, 8 GB, virtio network card) under UEFI and BIOS, each from a fresh copy of the base, Proxmox VE 9.3 (`pve-manager` 9.3.1, kernel 7.0.14-31-pve): `running` with no failed units, node named after the disk, its own host keys and machine ID, the web interface answers, `vmbr0` holds iPXE's address and renews it; `ifreload -a`, and a new bridge applied through Proxmox's API (as "Apply Configuration" does), left the root disk and `vmbr0` alone; a VM's network card joined `vmbr0`; `apt update` without errors; clean power-off; at the second boot `/etc/hosts` and `/etc/network/interfaces` were unchanged, and a bridge made in Proxmox was kept. The two additions for the keys and the figures given with them, 2026-12-23 (`pve-manager` 9.3.1, kernel 7.0.14-36-pve, 4 GB, UEFI, some runs BIOS): also a clean second boot, and restarts of `pve-cluster` and `pveproxy`, with no failed units; SSH login while `pve-cluster` was stopped; the key accepted after its removal in Proxmox, refused after its removal in both files. Not tested: a real PC, a real power cut (the virtual machine was stopped hard; the iSCSI server ran on), a cluster of such nodes.

## iPXE examples

Two iPXE scripts in [examples/](examples/). Both find the disk by the machine's MAC address (lower-case, with hyphens), so the same script works for every machine. They use `${next-server}` as the target's address and the default `ISCSI_IQN`; change both if yours differ. Run them from your iPXE boot flow, for example as the per-machine script `ipxe/hosts/<mac>.ipxe` that the boot script of [ipxe-build](../ipxe-build/README.md) chains.

| Script | What it does |
|---|---|
| [iscsi-disk.ipxe](examples/iscsi-disk.ipxe) | Boots the disk `<os>-<mac>` with `sanboot` (`os` is `debian` unless set before, e.g. `set os proxmox`). If that fails, it returns so the normal boot goes on. |
| [iscsi-install.ipxe](examples/iscsi-install.ipxe) | Attaches the disk `<os>-<mac>` (`set os fcos`) with `sanhook` and boots it. If the disk is empty, it chains `ipxe/matchbox.ipxe` from the TFTP server, which must hand the machine to a Matchbox you run yourself, whose profile starts an installer that installs onto the attached disk. The `ipxe-build` image writes `ipxe/matchbox.ipxe` when it runs with `MATCHBOX_ENABLED=1`. For systems that install themselves from a live system, such as Fedora CoreOS. |

The OS on the disk must bring its own iSCSI client that takes over from the iBFT; `get-debian-iscsi-disk.sh` and `get-proxmox-iscsi-disk.sh` prepare their systems that way.

## Differences from upstream

No patches; Debian's tgt package without a `targets.conf`. `iscsi-disk` makes the targets with `tgtadm`: one target per disk named after the disk, the disk at LUN 1, access by address list instead of `ALL`, no CHAP, serial number and device ID from the disk name, thin provisioning on, and pings every 15 seconds with the connection closed after 4 missed ones (tgt's default: no pings). Reasons for each: [UPSTREAM.md, tgt](../UPSTREAM.md#tgt-iscsi-service).
