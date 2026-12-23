# nfs-build

An NFS server for diskless machines: it serves root file systems over NFSv4.2 and NFSv3 from a host directory. It runs [nfs-ganesha](https://github.com/nfs-ganesha/nfs-ganesha), a user-space server, so the host needs no kernel NFS server or module. The image also has `nfs-root`, a tool that makes one root per machine from a shared clean root.

Image: `ghcr.io/vholck/pxe-builds/nfs` (tags: the commit SHA and `latest`). Built by [build-nfs.yml](../.github/workflows/build-nfs.yml); by hand, from the top of the repository (the base image, `IMAGE_DEBIAN_TRIXIE`, and the source of NFS-Ganesha, `GANESHA_DEBIAN_VERSION` and `GANESHA_DSC_SHA256`, come from [build.env](../build.env)): `set -a; . ./build.env; set +a; . build-info/settings.sh`, then `docker build $(settings_args nfs-build/Dockerfile | sed 's/^/--build-arg /') --build-context build-info=build-info -t local/pxe-nfs nfs-build`. The build compiles NFS-Ganesha from Debian's source package and stops when `trixie-backports` has another version than the pinned one.

## Exports

The container serves two exports from the directory mounted at `/srv/nfs`:

| Export | Directory | Access | For |
|---|---|---|---|
| `/rw` | `/srv/nfs/rw` | read-write | one root per machine (`/rw/<name>`) |
| `/ro` | `/srv/nfs/ro` | read-only | shared roots, and the clean roots that `nfs-root` copies from |

A client mounts `<server>:/rw/<name>` or `<server>:/ro/<name>`. NFSv3 clients use the same paths as NFSv4 clients. NFSv3 has no lock manager here, so NFSv3 clients mount with `nolock` (a kernel NFS root does that anyway). Only TCP is served.

A layered root (`nfs-root create --layered`) also appears under `/rw/<name>`, as an export of its own. Its changes are kept in `/srv/nfs/layers/<name>/`.

## Running it

The entrypoint (`start.sh`) does this at every start:

1. Creates `/srv/nfs`, `rw/`, `ro/` and `layers/` if they are missing. A directory owned by root (Docker creates a missing bind-mount source as root) is given to `PUID:PGID`. This also happens while the server is off, so roots can be put in place first.
2. If `NFS_ENABLED` is not `1`, it logs that and sleeps; no server runs.
3. Writes `/etc/ganesha/ganesha.conf`, mounts the current version of each versioned clean root (see [Versioned clean roots](#versioned-clean-roots)), mounts the layered roots again and writes their exports.
4. Starts dbus, rpcbind and `ganesha.nfsd` (logs go to the container's output). Every 10 s it checks whether a versioned clean root has a new current version and mounts it.

On `docker stop` it stops Ganesha and waits up to 5 seconds before it kills it, so the container ends within Docker's default 10 seconds.

The container exits with status 1 when it has no network interface other than `lo`. This is for running it in another container's network namespace (`network_mode: service:<name>` or `--network container:<name>`): when that container is restarted, it gets a new namespace, and this one is left with only `lo`. With a restart policy, Docker then starts it again in the new namespace.

### Environment

| Variable | Default | Required | Meaning |
|---|---|---|---|
| `NFS_ENABLED` | `0` | yes, set `1` | `1` starts the server. Any other value only prepares the directories and sleeps. |
| `NFS_CLIENTS` | `LAN_SUBNET` | no | Who may mount: addresses, networks or host names, comma-separated (Ganesha's `Clients` list). |
| `LAN_SUBNET` | none | yes, unless `NFS_CLIENTS` is set | Your network in CIDR notation (e.g. `192.0.2.0/24`), used as the client list when `NFS_CLIENTS` is empty. The container stops with an error when neither is set. |
| `NFS_LOG_LEVEL` | `EVENT` | no | Ganesha's `Default_Log_Level` (e.g. `INFO`, `DEBUG`). |
| `PUID` | `500` | no | Owner (user id) given to root-owned data directories at start. |
| `PGID` | `500` | no | Group id for the same. |

### Mounts

| Container path | What goes there |
|---|---|
| `/srv/nfs` | A host directory you mount. Holds `rw/` (machine roots), `ro/` (clean and shared roots) and `layers/` (the changes of layered roots). |

The roots are ordinary directory trees, owned and permissioned as on a real disk. Put a clean root in `ro/<name>/` with any tool that keeps owners, modes and special files (for example `tar --numeric-owner` or `cp -a` as root).

### Ports

All TCP:

| Port | Service |
|---|---|
| 2049 | NFS (NFSv4 needs only this one) |
| 111 | rpcbind (NFSv3) |
| 20048 | mount service (NFSv3) |

With host networking, the host must not run its own rpcbind or NFS server on these ports.

### Capabilities and limits

The container does not need `--privileged`, but it needs:

- **`cap_add: DAC_READ_SEARCH`**: Ganesha's VFS back end opens files by handle (`open_by_handle_at`).
- **`cap_add: SYS_ADMIN`**: needed by the VFS back end, and by `nfs-root` to mount layered roots (overlay mounts).
- **`cap_add: SYS_RESOURCE`**: Ganesha sets `PR_SET_IO_FLUSHER` and stops without it.
- **Open-file limit 4096** (`ulimits: nofile`): with Docker's default of about a million, Ganesha's RPC library fails ("fd 1024 hook failed") and nothing listens.

A limit for the systems that run from an export: **file capabilities do not reach the clients.** NFS carries no `security.capability` attribute, so a program that has capabilities in the exported folder (`setcap`, or set by a package) has none on a machine that runs from it (checked with NFSv3 and NFSv4.2: `getcap` on the client shows nothing). `ping` works without where `net.ipv4.ping_group_range` allows it, which is systemd's default; a program that needs a capability must be run as root there.

### Example

Compose:

```yaml
services:
  nfs:
    image: ghcr.io/vholck/pxe-builds/nfs:latest
    restart: unless-stopped
    init: true
    network_mode: host
    environment:
      NFS_ENABLED: "1"
      NFS_CLIENTS: 192.0.2.0/24
      PUID: "1000"
      PGID: "1000"
    cap_add: [DAC_READ_SEARCH, SYS_ADMIN, SYS_RESOURCE]
    ulimits:
      nofile: { soft: 4096, hard: 4096 }
    volumes:
      - /path/to/nfs-data:/srv/nfs
```

`docker run`:

```sh
docker run -d --name nfs --restart unless-stopped --init --network host \
  -e NFS_ENABLED=1 -e NFS_CLIENTS=192.0.2.0/24 \
  --cap-add DAC_READ_SEARCH --cap-add SYS_ADMIN --cap-add SYS_RESOURCE \
  --ulimit nofile=4096:4096 \
  -v /path/to/nfs-data:/srv/nfs \
  ghcr.io/vholck/pxe-builds/nfs:latest
```

A client at 192.0.2.50 then mounts, for example, `192.0.2.10:/rw/web1` (server at 192.0.2.10). On the kernel command line of a diskless Linux machine that is `root=/dev/nfs nfsroot=192.0.2.10:/rw/web1,vers=4.2 ip=dhcp rw`, or with `vers=3,nolock` for NFSv3.

## nfs-root: one root per machine

`nfs-root` runs inside the container:

```sh
docker exec <container> nfs-root <command> ...
```

| Command | What it does |
|---|---|
| `list` | Lists the clean roots (`/ro`) and the machine roots (`/rw`); layered ones with their clean root and the size of their changes. |
| `list --json` | The same, the versions and the connected NFS clients, as one JSON object (see [Status file](#status-file-statusjson)). |
| `create <clean> <name>` | Copies `/ro/<clean>` to `/rw/<name>`. Fails if `<name>` exists. |
| `create --layered <clean> <name>` | Makes `/rw/<name>` without a copy: an overlay of the clean root and a layer that holds only this machine's changes. |
| `reset <clean> <name>` | Deletes `/rw/<name>` and makes it again from `/ro/<clean>`, as a copy or layered as it was. |
| `delete <name>` | Deletes `/rw/<name>`. A clean root in `/ro` is not deleted by this command; delete it on the host once no layered root uses it. |
| `save <name> <clean>` | Copies `/rw/<name>` to `/ro/<clean>` as a new clean root (fails if it exists), with an empty machine ID and without the machine's SSH host keys. When the root has Debian's `ssh.service` (Debian, Ubuntu, Raspberry Pi OS) and nothing that makes host keys at boot (a machine root made from a clean root that still had keys), it adds what the [roots images](../roots-build/README.md) use, so every machine makes its own at boot: the drop-in `sshd-keygen.service.d/every-boot.conf` when an enabled `ssh.service` or `ssh.socket` pulls in the distribution's `sshd-keygen.service`, otherwise `ssh.service.d/hostkeys.conf` (`ssh-keygen -A` before `sshd -t`). It warns when neither `ssh.service` nor `ssh.socket` is enabled: machines that boot such a clean root shared get no SSH server. |
| `rebase <clean> <name>...` | Moves machine roots to the clean root `/ro/<clean>`, typically a newer version of the system, and keeps each machine's data and identity (see below). A copy stays a copy, a layered root stays layered. |
| `versions` | Lists the versioned clean roots: each version, which one is current, and what still uses the others. |
| `prune <clean> [<keep>]` | Deletes old versions of a versioned clean root (see [Versioned clean roots](#versioned-clean-roots)). |

A typical cycle: boot a machine from its own copy, install and set up what you want, power it off, `save` it as a new clean root.

- **Identity:** a new root gets `/etc/hostname` = `<name>` (if the clean root has `/etc`), the `127.0.1.1` line in `/etc/hosts` set to `<name>` (if it has one), an empty `/etc/machine-id` (systemd makes a new one at the first boot; a second copy in `/var/lib/dbus/machine-id` is removed), and SSH host keys of its own. A clean root of the [roots images](../roots-build/README.md) has no host keys and makes missing ones at every boot, so the machine makes its own at its first boot and keeps them on its root. A clean root that has host keys (an older one, or one saved by hand) gets new ones at `create` and `reset`, and so does one with Debian's `ssh.service` that has no keys and nothing that makes them at boot (Debian's `sshd-keygen.service` runs only on systemd's first boot, which an empty machine ID is not).
- **Names:** a plain directory name of letters, digits, `.`, `_` and `-`, not starting with a dot.
- **Copies** use `cp -a --reflink=auto`: instant on a host file system with reflinks (Btrfs, XFS), a full copy elsewhere.
- **Layered roots** cost only the space of the changes and are made or reset at once. Their clean root must not change or go away while they use it: to update, save a new clean root under a new name, or use [versioned clean roots](#versioned-clean-roots).
- Power a machine off before `reset`, `delete` or `rebase`: its root disappears under it.

**Updating the system for all machines while each keeps its own data** (`rebase`). Make the new version as a clean root (boot one machine from its own copy, update it, power it off, `save` it under a new name), then move every machine root to it:

```sh
docker exec <container> nfs-root rebase debian-2026-12 web1 web2 web3
```

For each machine, `rebase` copies the paths of its keep list aside, makes the root again from the new clean root (a new identity, as with `create`), and puts the kept paths back over it, each as a whole. Everything else comes from the new clean root: programs or settings that were changed on one machine only and are not on its keep list are gone. The default keep list is the machine's data and identity:

```
/home
/root
/var/log
/etc/hostname
/etc/hosts
/etc/machine-id
/etc/ssh/ssh_host_*
```

A machine root can have its own list in `/etc/nfs-root.keep`, which replaces the default: one absolute path per line, `*` allowed, `#` starts a comment (for example add `/var/lib/postgresql` or `/etc/myapp`). Keep the identity lines in it, or the machine gets a new machine ID and new SSH host keys. Do not keep a package manager's database (`/var/lib/dpkg`, `/var/lib/apt`, `/lib/apk`) or anything else that describes the installed system: it would no longer match the new one. Accounts are part of the system: create users in the clean root, so that their IDs match the kept `/home`. The kept paths are copied aside to `/srv/nfs/.rebase/<name>` first and that copy is removed when the new root is ready; if a rebase stops halfway, the copy stays there and a new rebase of that machine refuses to start until it is removed. The idea is the same as Fedora's `readonly-root` state list or NixOS's impermanence: name what is kept, and let everything else come from the system; here it is applied on the server when the system changes, so the machines need nothing installed for it.

The entrypoint also uses `nfs-root mount-layers` (mount every layered root and write its exports), `nfs-root mount-current` (see below) and `nfs-root write-status` (see the next section); they are not meant to be run by hand.

## Status file: status.json

The container keeps the output of `nfs-root list --json` in `status.json` at the top of the directory mounted at `/srv/nfs`, for monitoring and web pages that read the directory without running commands in the container. It is written at start, every 30 seconds while the server runs (once while `NFS_ENABLED` is not `1`), and after every `nfs-root` command that changes roots, also one that failed halfway. Each write goes to a temporary file in the same directory that is then renamed, so a reader never sees half a file; mode 644, owner `PUID:PGID`. A failure to write it is ignored: it never stops or holds up the server.

```json
{"updated": "2026-12-01T10:00:00Z",
 "clean": [{"name": "debian-arm64", "versioned": true, "current": "debian-arm64@20261201-1a2b3c4",
            "versions": ["debian-arm64@20261201-1a2b3c4", "debian-arm64@20261115-9f8e7d6"],
            "mounted_below": ["debian-arm64@20261115-9f8e7d6"]}],
 "machine": [{"name": "web1", "layered_on": "debian-arm64@20261115-9f8e7d6", "changes_bytes": 52428800},
             {"name": "web2", "layered_on": null, "changes_bytes": null}],
 "clients": [{"ip": "192.0.2.50", "nfsv3": false, "nfsv4": true, "last_seen": "2026-12-01T09:59:41Z"}]}
```

| Field | Meaning |
|---|---|
| `updated` | When the file was written (UTC). |
| `clean[].name` | A clean root in `/ro`. |
| `clean[].versioned` | `true` for a [versioned clean root](#versioned-clean-roots). |
| `clean[].current` | The version `<name>@current` points to; `null` if not versioned. |
| `clean[].versions` | All complete versions, newest first; `[]` if not versioned. |
| `clean[].mounted_below` | Earlier versions still mounted below the current one until the container restarts. |
| `machine[].name` | A machine root in `/rw`. |
| `machine[].layered_on` | The clean root (version) a layered root is made on; `null` for a copy. |
| `machine[].changes_bytes` | Space used by a layered root's changes, in bytes; `null` for a copy or if it cannot be read. Measured with `du` at most every 5 minutes per root and reused in between, since `du` over a large layer is slow. |
| `clients[].ip` | Address of an NFS client the server knows (IPv4-mapped addresses as plain IPv4; the server's own loopback left out). |
| `clients[].nfsv3`, `clients[].nfsv4` | Whether the client used NFSv3, or NFSv4.0, 4.1 or 4.2. |
| `clients[].last_seen` | The client's last request (UTC). |

The clients come from Ganesha's DBus interface (`ShowClients`); `clients` is `[]` when the server is not running. Names made by `nfs-root` need no escaping; in a name made by hand, control characters are written as `?`.

## Records

At every start, also while `NFS_ENABLED` is not `1`, the container writes two files into `build-info/nfs/` at the top of the directory mounted at `/srv/nfs` ([format](../README.md#build-and-settings-records)); mode 644, owner `PUID:PGID`. The directory is beside `rw/` and `ro/`, so no client can mount it. A failure to write them is logged and never stops the server.

| File | Holds |
|---|---|
| `build.json` | the NFS-Ganesha package version and the patches applied, and the commit and CI run that built the image |
| `settings.json` | `NFS_ENABLED`, `NFS_CLIENTS`, `LAN_SUBNET` (with which of the two decides who may mount), `NFS_LOG_LEVEL`, `PUID`, `PGID`, each beside the image's default. None is a secret |

## Versioned clean roots

A clean root that is updated while machines run on it would pull their root away from under them (stale file handles), and a layered root must never see its clean root change. So a clean root can come in versions that never change once written:

| Path in `/srv/nfs/ro/` | What it is |
|---|---|
| `<name>@<version>/` | One version of the root, e.g. `debian-arm64@20261201-1a2b3c4`. Never changed after it is complete. |
| `<name>@current` | A symlink to the current version (relative, e.g. `debian-arm64@20261201-1a2b3c4`). Written by whatever installs versions (for example a stage container, see [roots-build](../roots-build/README.md)), always by an atomic rename. |
| `<name>/` | An empty directory on which the container bind-mounts the current version. Clients mount `/ro/<name>` and need no change when the version changes. |

What happens when `<name>@current` points to a new version: within 10 s the container mounts it on `/ro/<name>`, over the previous one, so there is no moment without a root there. A machine that boots or mounts afterwards gets the new version; a machine that is running keeps the version it started with, because the server's file handles name files, not paths (tested with NFSv4.2 and NFSv3 clients holding open files, also across a restart of the server). The server's configuration does not change and it is not reloaded: Ganesha cannot change an export's path while it runs (it refuses the change and drops the export), and moving a pseudo path from one export to another broke NFSv4 lookups and then stopped the server when the export was removed.

- **On the host itself** `ro/<name>` looks empty: the mount exists only inside the container. Look at `ro/<name>@current` there.
- **`<clean>` in `create`, `reset` and `rebase`** means its current version. A layered root records the version it was made on (`nfs-root list` shows it), so its lower layer never changes. To move a machine root to the current version, keeping its data and identity: `nfs-root rebase <name> <machine>...`. `<clean>@<version>` names one version explicitly.
- **A clean root of its own at `ro/<name>`** (made by hand or by a script, before versions existed) is renamed to `ro/<name>@local-<date and time>` when `ro/<name>@current` appears, and layered roots on it are pointed to the new name. A rename keeps the files, so machines running on it keep their root.
- **Old versions** stay until `prune` deletes them. `nfs-root prune <name> [<keep>]` keeps the current version, the `<keep>` newest others (default 1), every version a layered root uses, a version that is still mounted below the current one (an earlier current version stays mounted underneath until the container restarts, and its directory cannot be deleted before that), and a version the server has files open in. The last check catches a machine that is reading from an old version, but not one that has everything it needs in its own memory: **a machine that still runs on a deleted version loses its root.** Restart machines on a shared root after an update, before pruning; they come back on the current version.
- A version directory being written is named `<name>@<version>.partial`; this tool ignores such names.

## Differences from upstream

Ganesha is Debian's 9.14 from `trixie-backports`, built here with nine [patches](patches/README.md): the fix of a race that made programs on NFSv4 roots hang (next section), two corrections to that fix, the fixes of CVE-2026-123042 and CVE-2026-147502, two for `chown` over NFSv4 and two for programs that wait for a file lock (the sections after it). The version, with the patches, is in the first lines of the container's log and in `build.json`. It is 9.14 instead of trixie's 6.5 because 6.5 breaks NFSv4 roots for Linux 6.19 and newer. The config differs from Ganesha's defaults: numeric owners only, waiting for a lock is left to the client, no grace period, no NFSv3 lock manager, TCP only, NFSv3 clients mount by the NFSv4 path, and no cache of directory contents or file attributes (the roots are also changed directly on the host). Reasons for each: [UPSTREAM.md, nfs-ganesha](../UPSTREAM.md#nfs-ganesha-nfs-service).

### Programs that hang for 5 seconds when they start

Older images, whose log names `nfs-ganesha 9.14-1~bpo13+1` without `+pxebuilds`, have Ganesha 9.14 without the first patch. On a machine with a writable NFSv4.1 or 4.2 root, a program started just as another copy of it ends can then hang for 5 to 15 seconds, for example a new SSH connection that shows no banner. The server mixes up the closing and the opening of the same file, and Linux waits 5 seconds before it goes on. Nothing is lost, and nothing is logged.

Update the image. Until then, mount with `vers=4.0` instead of `vers=4.2`: with it Linux sends the opens and closes of one user one after the other, and the test that caused dozens of these waits with 4.1 and 4.2 caused none. `vers=4.1` does not help. The `chown` fault below is in NFSv4.0 too.

### `chown` fails with "Invalid argument"

The same older images refuse some owners over NFSv4 (4.0, 4.1 and 4.2): user and group numbers with 4 or 8 digits, so also 1000, the first normal user of most systems. `useradd -m` then leaves the home directory owned by root without an error, and `chown -R`, `tar` or `systemd-tmpfiles` report "Invalid argument". In rare cases a group with a digit too many was stored.

Update the image, remount or restart the machine, and set the owners of the affected files again, for example `chown -R user:user /home/user`. NFSv3 is not affected.

### A program that waits for a file lock fails with "Input/output error"

The same older images do this over NFSv4.1 and 4.2 on Linux 6.12 and later, when a program waits for a lock (`F_SETLKW`, `lockf`) that another program holds. Requests that do not wait, and locks nobody else holds, work. Update the image.

When several programs keep taking the same lock, their order is not fair: a program that waits asks again after 1 to 30 seconds, so others can get the lock many times before it. The wait has no upper limit. With eight programs on one machine, the longest wait measured was a minute and a half. When two machines share a file, it can be worse: while one machine kept taking the lock for 1 second with pauses of 10 ms, a program on the other was still waiting after 4 minutes in 3 of 4 runs. Machines that each have their own root are not affected by this. Older images hand such a lock over very slowly with NFSv4.0 too.
