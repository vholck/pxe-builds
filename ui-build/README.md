# ui-build

Web pages and a JSON API that show a network-boot deployment built from these images: dnsmasq as ProxyDHCP and TFTP server, the stage images in its TFTP root, and optionally Matchbox, the [nfs](../nfs-build/) and the [iscsi](../iscsi-build/) service. It shows:

- **Machines**: every machine that has asked the deployment for anything, known or not, with its platform and firmware, what it boots, what decides that, when it last booted and how far that boot got.
- **A page per machine**: what decides its boot and why (host script, Matchbox group, default, in the order the boot script tries them), what Matchbox would answer it now, its host script, and a timeline of its boots read from the logs. A name and a note can be given to it.
- **Roots**: the NFS roots (clean roots with their versions, machine roots), the NFS clients, and which machines are configured to use each root.
- **Disks**: the iSCSI bases and disks, which machine is connected to each, and which machines are configured to use it.
- **Deployed**: what each image recorded about itself in `build-info/` of the mounted data directories (what it was built from and the settings it started with, see [Build and settings records](../README.md#build-and-settings-records); the older files of an image without these records are shown as they are), which optional services are on, which Raspberry Pis have their own firmware directory (UEFI), the ui's own settings (as set and as in effect), the logs it reads, free disk space.

Every page is rendered on the server from the same data the API returns; the pages need no JavaScript. Every page and every API answer carries the instance name, so that two deployments (an everyday one and a test one, say) are not mistaken for each other.

Image: `ghcr.io/vholck/pxe-builds/ui` (tags: the commit SHA and `latest`), for linux/amd64 and linux/arm64. Built by [build-ui.yml](../.github/workflows/build-ui.yml); by hand: `docker build -t local/pxe-ui ui-build` (BuildKit), or `docker buildx build --platform linux/amd64,linux/arm64 ...`. One static Go binary (standard library only) in an empty (`scratch`) image of about 14 MB.

It only reads the deployment. The one thing it writes is its own data directory: the names and notes given to machines, the boot history it has read from the logs, and its own two records (`build-info/ui/build.json` with the Go version and the commit and CI run that built the image, `build-info/ui/settings.json` with its variables as started, each beside its default; [format](../README.md#build-and-settings-records)). It has no secret among its variables.

## How it gets its data

It needs no Docker socket and runs no command in another container. It reads files, and the neighbour table of the network it shares with dnsmasq:

| Source | Mounted at | What it gives |
|---|---|---|
| dnsmasq's log, copied to a file | `/log/dnsmasq.log`, `/log/dnsmasq.log.1` | every ProxyDHCP answer (MAC, client architecture, vendor and user class, dnsmasq's tags, boot file) and every TFTP request (file, client address, sent / not found / stopped) |
| Matchbox's log, copied to a file | `/log/matchbox.log`, `/log/matchbox.log.1` | every request to Matchbox with its labels (MAC, UUID, serial, host name, domain, arch), and whether a profile was found |
| the TFTP root | `/tftp` | host scripts `ipxe/hosts/<mac>.ipxe`, `ipxe/matchbox.ipxe` (present while Matchbox is on), `build-info/`, the Pis' `<serial>/` directories |
| every mounted directory above and the ui's own | `/tftp`, `/matchbox`, `/nfs`, `/iscsi`, `/log`, `/data` | `build-info/<image>/` at its top: the image's `build.json` and `settings.json` ([format](../README.md#build-and-settings-records)), and other small files it wrote there |
| Matchbox's data directory | `/matchbox` | `groups/*.json`, `profiles/*.json` |
| the nfs service's data directory | `/nfs` | `status.json` ([format](../nfs-build/README.md#status-file-statusjson)) |
| the iscsi service's data directory | `/iscsi` | `status.json` ([format](../iscsi-build/README.md#status-file-statusjson)) |
| the shared network namespace | `/proc/net/arp` | which MAC has which IP address now |
| HTTP to Matchbox | `http://127.0.0.1:8080` | the preview of the script Matchbox gives a machine (machine page only) |

All of these may be missing: a service that is off gives a page that says so.

### dnsmasq: also write the log to a file

dnsmasq writes its log to a file as well as to the container's output (`docker logs` keeps working) with `--log-facility=<file>`; with `-d` it still logs to the output. The file needs a size limit: move it to `.1` and send dnsmasq `SIGUSR2`, which makes it open a new file. The new file is created with mode 640, so keep both files readable for the ui (it runs as `PUID:PGID`). With the dnsmasq image of [examples/compose](../examples/compose/docker-compose.yml) (Alpine, busybox), the service's start command becomes:

```yaml
    entrypoint: ["/bin/sh", "-c"]
    command:
      - |
        dnsmasq -d --conf-file=/config/dnsmasq.conf --log-facility=/log/dnsmasq.log &
        pid=$$!
        trap 'kill $$pid' TERM INT
        while kill -0 $$pid 2>/dev/null; do
          if [ "$$(stat -c %s /log/dnsmasq.log 2>/dev/null || echo 0)" -gt 2000000 ]; then
            mv -f /log/dnsmasq.log /log/dnsmasq.log.1 && kill -USR2 $$pid
          fi
          chmod 644 /log/dnsmasq.log /log/dnsmasq.log.1 2>/dev/null
          sleep 10 & wait $$!
        done
        wait $$pid
```

with a volume (a named volume `logs`, say) at `/log`. (`$$` is compose's escape for `$`.) The dnsmasq configuration of [ipxe-build](../ipxe-build/) has `log-dhcp` on, which the ui needs. dnsmasq must log in UTC, the image's default: do not set `TZ` in its container. The file has no year in its times; the ui takes the year of the file's modification time and counts on across New Year.

### Matchbox: also write the log to a file

Matchbox logs only to its output. Copy it through `tee`, and copy and empty the file above 2 MB:

```yaml
    entrypoint: ["/bin/sh", "-c"]
    command:
      - |
        mkfifo /tmp/log.fifo 2>/dev/null
        tee -a /log/matchbox.log < /tmp/log.fifo &
        /matchbox -address=0.0.0.0:8080 -data-path=/var/lib/matchbox -assets-path=/var/lib/matchbox/assets > /tmp/log.fifo 2>&1 &
        pid=$$!
        trap 'kill $$pid' TERM INT
        while kill -0 $$pid 2>/dev/null; do
          if [ "$$(stat -c %s /log/matchbox.log 2>/dev/null || echo 0)" -gt 2000000 ]; then
            cp /log/matchbox.log /log/matchbox.log.1 && truncate -s 0 /log/matchbox.log
          fi
          sleep 10 & wait $$!
        done
        wait $$pid
```

with the same volume at `/log`. A line written between the copy and the emptying is lost; that is rare and costs one request.

The ui follows both kinds of rotation (rename, and copy and empty), reads what was left in `.1` first, and remembers in its data directory how far it has read, so it goes on where it stopped after a restart and keeps its history when the logs rotate away.

## Running it

The program does this at start:

1. If `UI_ENABLED` is not `1`, it logs that and sleeps; nothing is served.
2. Creates `/data` if it is missing; a `/data` owned by root (Docker creates a missing bind-mount source as root) is given to `PUID:PGID`. Then it switches from root to `PUID:PGID` and never runs as root again (it needs no root: the port is above 1024 and `/proc/net/arp` is readable by everyone). Started as another user (`user:` in compose), it stays that user.
3. Serves the pages and the API on `UI_PORT`, and every 5 seconds reads what is new in the logs, the neighbour table and the status files.

The container exits with status 1 when it has no network interface other than `lo`. This is for running it in another container's network namespace (`network_mode: service:<name>`), which it needs for `/proc/net/arp` and for Matchbox on `127.0.0.1`: when that container is restarted, it gets a new namespace and this one is left with only `lo`. With a restart policy, Docker then starts it again in the new namespace. On `docker stop` it saves its state and ends at once.

The image has a health check (`/pxe-ui healthcheck`, a request to `/healthz`).

### Environment

| Variable | Default | Meaning |
|---|---|---|
| `UI_ENABLED` | `0` | `1` starts the service. Any other value only logs that and sleeps. |
| `UI_PORT` | `8082` | TCP port of the pages and the API. Not 8080 (Matchbox) and not 8081 (the proxmox answer server), which may share the network. |
| `UI_INSTANCE_NAME` | the container's host name | Name of this deployment, shown in the bar of every page, first in the browser tab's title, and in every API answer. |
| `UI_INSTANCE_COLOUR` | `#3a6ea5` | Colour of the bar: `#rgb`, `#rrggbb` or a CSS colour name. Anything else is ignored. |
| `UI_PEERS` | _(empty)_ | Links to the pages of other deployments in the bar: `name=url,name=url` (for example `lab=http://192.0.2.20:8081`). Only links; no data goes from one to the other. |
| `UI_CLIENTS` | `LAN_SUBNET` | Who may connect: addresses and networks in CIDR notation, separated by commas or spaces (for example `192.0.2.0/24, 198.51.100.7`). Host names are not accepted. Others get HTTP 403. The container's own loopback is always allowed (health check). |
| `UI_HIDE_MACS` | _(empty)_ | Machines left out of every page and API answer: MAC addresses separated by commas or spaces (for example `02:00:00:00:00:01, 02-00-00-00-00-02`). For addresses that are not machines, such as the made-up ones a DHCP test tool sends. Their requests are still read, so they are not shown under another machine. `/api/v1/instance` lists the setting as `hidden_macs`. The container stops with an error on a value that is not a MAC address. |
| `LAN_SUBNET` | none | Your network in CIDR notation, used as the client list when `UI_CLIENTS` is empty. The container stops with an error when neither is set. |
| `MATCHBOX_ENABLED` | _(not set)_ | `1`: Matchbox is on, `0`: off, as for the ipxe-build stage. Not set: on while `ipxe/matchbox.ipxe` exists in the TFTP root (the stage writes it only with `MATCHBOX_ENABLED=1`). Decides whether Matchbox groups count in "what decides the boot". |
| `UI_MATCHBOX_URL` | `http://127.0.0.1:8080` | Where Matchbox is asked for the preview. |
| `PUID` | `500` | User the program runs as, and owner given to a root-owned `/data`. |
| `PGID` | `500` | Group for the same. |

### Mounts

| Container path | Access | What goes there |
|---|---|---|
| `/tftp` | read-only | The TFTP root dnsmasq serves. |
| `/matchbox` | read-only | Matchbox's data directory (`groups/`, `profiles/`). |
| `/nfs` | read-only | The data directory of the nfs service (`status.json`). |
| `/iscsi` | read-only | The data directory of the iscsi service (`status.json`). |
| `/log` | read-only | The copies of the dnsmasq and Matchbox logs (see above). |
| `/data` | read-write | The ui's own data. |

Mount the five sources read-only: the program only ever opens them for reading (a test checks that no code outside its data store can create, change or remove a file), and read-only mounts make that hold whatever the code does.

### Its own data: /data

| File | What it holds |
|---|---|
| `machines.json` | One entry per MAC: name and note (given on the machine's page), Pi serial when seen, last platform and firmware, first and last seen, last address, last labels sent to Matchbox. |
| `history.json` | The boots of each machine (the last 50), the IP-to-MAC bindings learnt, the Pi serials, the TFTP requests that could not be given to a MAC, and how far each log has been read. |

Each write goes to a temporary file in the same directory that is then renamed. Deleting the directory loses the names, notes and history and nothing else; the logs that are still there are then read again from the start.

### Example

Compose (in the network of the dnsmasq service, as in [examples/compose](../examples/compose/docker-compose.yml)):

```yaml
services:
  ui:
    image: ghcr.io/vholck/pxe-builds/ui:latest
    restart: unless-stopped
    network_mode: service:dnsmasq
    environment:
      UI_ENABLED: "1"
      UI_PORT: "8082"
      UI_INSTANCE_NAME: lab
      UI_INSTANCE_COLOUR: "#b03a2e"
      UI_PEERS: home=http://192.0.2.10:8082
      LAN_SUBNET: 192.0.2.0/24
      MATCHBOX_ENABLED: "1"
      PUID: "1000"
      PGID: "1000"
    volumes:
      - /path/to/tftp:/tftp:ro
      - /path/to/matchbox:/matchbox:ro
      - /path/to/nfs-data:/nfs:ro
      - /path/to/iscsi-data:/iscsi:ro
      - logs:/log:ro
      - /path/to/ui-data:/data
```

`docker run`:

```sh
docker run -d --name pxe-ui --restart unless-stopped --network container:dnsmasq \
  -e UI_ENABLED=1 -e UI_PORT=8082 -e UI_INSTANCE_NAME=lab -e LAN_SUBNET=192.0.2.0/24 \
  -e PUID=1000 -e PGID=1000 \
  -v /path/to/tftp:/tftp:ro -v /path/to/matchbox:/matchbox:ro \
  -v /path/to/nfs-data:/nfs:ro -v /path/to/iscsi-data:/iscsi:ro \
  -v pxe-logs:/log:ro -v /path/to/ui-data:/data \
  ghcr.io/vholck/pxe-builds/ui:latest
```

The pages are then at `http://<dnsmasq's address>:8082/`.

## Pages and API

| Page | API | Content |
|---|---|---|
| `/` | `GET /api/v1/machines` | The machines, newest boot first, and the addresses whose requests could not be given to a MAC. |
| `/machines/<mac>` | `GET /api/v1/machines/<mac>` | One machine: what decides its boot, its host script, Matchbox's answer for it (add `?preview=0` to the API call to skip asking Matchbox), its boots with every event. |
| `/roots` | `GET /api/v1/roots` | NFS roots and clients. |
| `/disks` | `GET /api/v1/disks` | iSCSI bases and disks. |
| `/deployed` | `GET /api/v1/deployed` | What each image recorded about itself (`images`: per image the directory it was read from, `build` and `settings` when it has those records, `notes` on a record that could not be read, the other small files in `files`), services, Pis with their own firmware directory, the ui's own settings (`ui_settings`), logs, free space. |
| | `GET /api/v1/instance` | The instance: name, colour, peers, version, port, clients, the state of each source directory. |
| | `GET /healthz` | `{"status": "ok"}`. |
| | `POST /machines/<mac>/name` | The one write: form fields `name` (up to 64 characters) and `note` (up to 500). Answers with a redirect to the machine's page. |

Every API answer is `{"instance": "<UI_INSTANCE_NAME>", "generated": "<time>", "data": ...}`. `<mac>` is accepted with colons or hyphens, in any case.

Times are shown in UTC with their age ("12 min ago"): without JavaScript a page cannot know the reader's time zone.

A browser that posts the name form from another site is refused (its `Origin` header must be this host). There is no login: anyone in `UI_CLIENTS` can read everything and set names. What the pages show (host scripts, Matchbox groups and profiles, MAC addresses, Pi serials) is mostly what TFTP and Matchbox's HTTP port already give anyone on the network. The traffic is plain HTTP.

## How the logs are read

### Joining TFTP requests to MAC addresses

A TFTP request names the client's IP address but not its MAC; a ProxyDHCP answer names the MAC but (mostly) not the IP. A request is given to the MAC whose binding to that address is the latest one that started no later than 10 s after the request and was confirmed within the 12 hours before it. Bindings come from, strongest first:

1. the neighbour table (`/proc/net/arp`), valid from when it was read;
2. a PC firmware's request to port 4011, whose log line has both;
3. a request for `ipxe/hosts/<mac>.ipxe` or `coreos/ignition/<mac>.ign` (the MAC in the file name);
4. a Raspberry Pi's `<serial>/` folder, once that serial is known for a MAC (from the `serial` label the Pi sent to Matchbox, or an earlier join);
5. when none of these is known: exactly one MAC got a ProxyDHCP answer from 60 s before to 5 s after the request. With two or more the request is not given to anyone.

The neighbour table says which machine has an address, not that the machine asked to boot. A binding known from it alone therefore starts no boot: it joins a request to a machine that is in a boot (it asked ProxyDHCP, or named itself in a path as in 3), and otherwise the request counts as not joined. So a host that only reads files from the TFTP server (monitoring, a test) is not listed as a booting machine.

A request that cannot be joined is tried again for 2 minutes of log time and then listed under its address ("Addresses without a known MAC"). Addresses change hands: each binding keeps the time it was valid, so an address reused by another machine later is joined to the right one.

### Boots and stages

A boot is the events of one MAC in time order. A new boot starts:

- after 15 minutes without an event of that machine;
- at a request of a Pi's boot ROM when the boot so far has already loaded firmware files (except bootcode.bin: a Pi 3's boot ROM loads it, and it asks DHCP again), or more than 20 s after the last event;
- at a request of a PC's firmware, or of a Pi's U-Boot or UEFI firmware (not of iPXE), when the boot so far has already loaded iPXE, or more than 60 s after the last event.

"Got to" is the furthest of these stages a boot reached:

| Stage | Seen as |
|---|---|
| ProxyDHCP answer | a `PXE(...)` answer for the MAC |
| firmware files (Pi) | the Pi firmware's files: `start*.elf`, `config.txt`, `bootcode.bin`, `fixup*.dat`, the device trees and overlays, `u-boot-rpi*.bin`, `bl31-rpi*.bin`, `RPI_EFI.fd` (from the root, `rpi/` or `<serial>/`) |
| iPXE loaded | an iPXE binary sent (`ipxe/*.efi`, `*.kpxe`), or a DHCP request with this iPXE's user class |
| boot script | `ipxe/boot.ipxe` sent |
| host script or Matchbox | `ipxe/hosts/<mac>.ipxe` sent, or `ipxe/matchbox.ipxe` sent and the Matchbox request (with or without a profile) |
| chained script | the default chain target (the boot file dnsmasq names to iPXE) or another `ipxe/*.ipxe` script sent |
| kernel, initrd or OS files fetched | other files over TFTP (kernels, initrds, `rpi/upstream/` device trees, Ignition configs), Matchbox `/assets/...` and `/ignition` requests |
| root in use | the nfs status file lists the machine's address as a client since the boot started, or the iscsi status file lists it connected to a disk |

A Matchbox `/assets/...` request has no MAC or address in Matchbox's log; it is given to the one machine Matchbox answered with a profile in the 5 minutes before, and to none when there were several. Downloads over HTTP from elsewhere (netboot.xyz, a distribution's mirror) are not seen.

The boot scripts of these images ask the TFTP server for a file under `ipxe/log/` that does not exist when something ends or fails; the request is the message. They are shown with the boot:

| Marker | Meaning |
|---|---|
| `chain-ended-leaving-ipxe` | the chain target ended without booting (netboot.xyz: "Boot from local hdd", also its choice after 5 minutes without a key); iPXE leaves with a failure status and the firmware goes on with its boot order |
| `chain-failed-attempt-<n>-error-<e>` | chaining the default failed, attempt n of 5, iPXE error e |
| `netbootxyz-signature-check-failed-error-<e>` | netboot.xyz's menu signature could not be checked |
| `fcos-failed-<version>`, `fcos-no-extra-initrd-<version>`, `fcos-no-tree-<file>` | Fedora CoreOS boot of the coreos image failed, found no extra initrd, found no device tree |

### Platform and firmware

| Platform | Recognised by |
|---|---|
| x86 BIOS | client architecture 0 without dnsmasq's tag `pi`; `ipxe.kpxe` or `undionly.kpxe` |
| x86-64 UEFI | client architecture 7 or 9; `snponly-x86_64.efi` |
| arm64 UEFI | client architecture 11 without the tag `pi` |
| Raspberry Pi | dnsmasq's tag `pi` (by MAC prefix) |
| Pi model | the firmware files it loads: `start4.elf`, `bcm2711`, `rpi4` = Pi 4; `bootcode.bin`, `start.elf`, `bcm2710`/`bcm2837`, `rpi3` = Pi 3; `bcm2712`, `rpi5` = Pi 5 |
| Pi under U-Boot | `u-boot-rpi*.bin` sent, `ipxe/snponly-arm64-rpi.efi` sent (U-Boot's fixed file name), or a DHCP request with the plain vendor class `PXEClient` after the boot ROM |
| Pi under UEFI | `RPI_EFI.fd` sent, a DHCP request with client architecture 11 from a Pi that is not iPXE, or `ipxe/snponly-arm64.efi` sent to a Pi |

The Deployed page also shows each `<serial>/` directory in the TFTP root: made by the [rpi-uefi](../rpi-uefi-build/) stage (marker file `.rpi-uefi-stage` with the model, build time from `<model>-uefi.txt`) or by hand (UEFI when it holds `RPI_EFI.fd`, U-Boot when it holds `u-boot*.bin`).

## What decides a machine's boot

In the order of `ipxe/boot.ipxe` of [ipxe-build](../ipxe-build/):

1. the host script `ipxe/hosts/<mac>.ipxe` in the TFTP root, when it exists (if it fails or returns, the boot goes on with step 2);
2. with Matchbox on, the group Matchbox matches for the machine's labels, and its profile;
3. otherwise the default, `IPXE_CHAIN_URI` (shown as the boot file dnsmasq last named to iPXE).

The labels are those of the machine's last request to Matchbox (`mac`, `uuid`, `serial`, `hostname`, `domain`, `arch`, as `ipxe/matchbox.ipxe` sends them; other labels, such as those a menu entry adds, are left out). For a machine that never asked Matchbox only its MAC and the `arch` of its platform are known; the page says so, since a group that selects on other labels may match it as well.

The group is chosen with Matchbox's own rule, taken from its source (`storagepb/group.go`, `server/server.go`, `http/parse.go`, `storage/filestore.go`): a group matches when every selector is among the labels with exactly the same value (a `mac` selector and the `mac` label both normalised to lower case with colons; other values compared as they are, case included); a group without selectors matches everything; groups with more selectors are tried first, and among the same number the one whose sorted `key=value` list is the greater string; the first match wins, and when its profile (`profiles/<id>.json`) is missing Matchbox answers 404 and tries no other group. The machine page also shows what Matchbox itself answers (`GET /ipxe` with the same labels and `ui_preview=1`, which this ui leaves out when it reads Matchbox's log; the request changes nothing in Matchbox).

## Configured and observed

| Shown | Configured (from the files) or observed (from the logs and status files) |
|---|---|
| what decides a boot, what it boots | configured: the files as they are now, not as they were at the boot |
| NFS root of a machine | configured: from `nfsroot=` and `nfs://` paths in its host script or Matchbox profile (with `${mac:hexhyp}` and similar filled in). The NFS server reports which addresses are its clients, not which root each has mounted, so a machine's mounted root cannot be observed |
| NFS client | observed by the server (address, protocol, last request) |
| iSCSI disk of a machine | configured: from `sanboot`/`sanhook iscsi:` and `iscsi_target_name=` in its script or profile. A name built from a variable other than the MAC (for example `${os}`) cannot be filled in |
| iSCSI connection | observed by the target (initiator and address) |
| "Got to", the timeline | observed in the logs |

## Limits

- What happens after the last TFTP or Matchbox request is not seen, except an NFS or iSCSI connection: a kernel that fails to start, a root that does not mount, an OS that stops looks the same as a boot that got that far.
- Downloads over HTTP from servers other than Matchbox are not seen.
- Joining by time can fail when several machines boot within the same minute and the neighbour table has no entry for them yet; their requests are then listed by address.
- The history keeps the last 50 boots and 300 events per boot of each machine.
- Lines read from the logs in the last 5 seconds before a stop are not kept.

## Differences from upstream

The program is this repository's own. The Go builder image is pinned (`golang:1.27.4-alpine3.24` in the [Dockerfile](Dockerfile) and in [build-ui.yml](../.github/workflows/build-ui.yml)); see [UPSTREAM.md](../UPSTREAM.md#pinned-versions).

## Tests

```sh
docker run --rm -v "$PWD/ui-build:/src" -w /src golang:1.27.4-alpine3.24 go test ./...
```

The tests use invented MAC addresses, serials and addresses. They cover the parsing of both kinds of dnsmasq lines and of Matchbox's log, the year of syslog times, both kinds of log rotation, joining requests to MACs (neighbour table, port 4011, file names, Pi serials, time, an ambiguous time, a reused address), boots and stages of an x86 BIOS, an x86-64 UEFI, a Pi 4 under U-Boot, a Pi 5 under UEFI and a Pi 3, Matchbox's group rule, the name form, `UI_CLIENTS`, `UI_HIDE_MACS`, and that the program never writes to the deployment (a check of the code, and a run of every page that compares every file before and after).
