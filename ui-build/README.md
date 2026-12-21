# ui-build

Web pages and a JSON API that show a network-boot deployment built from these images: dnsmasq as ProxyDHCP and TFTP server, the stage images in its TFTP root, and optionally Matchbox, the [nfs](../nfs-build/) and the [iscsi](../iscsi-build/) service. It shows:

- **Machines**: every machine that has asked the deployment for anything, known or not, with its platform and firmware, what it boots, what decides that, when it last booted and how far that boot got.
- **A page per machine**: what decides its boot and why (host script, Matchbox group, default, in the order the boot script tries them), what Matchbox would answer it now, its host script, and a timeline of its boots read from the logs. A name and a note can be given to it.
- **The boot menu** (on unless `UI_MENU=0`): an iPXE script, made at the moment a machine asks, that lists the systems this deployment can boot on that machine. The machine's page shows the same list and, for every system left out, why. See [Boot menu](#boot-menu).
- **Roots**: the NFS roots (clean roots with their versions, machine roots), the NFS clients, and which machines are configured to use each root.
- **Disks**: the iSCSI bases and disks, which machine is connected to each, and which machines are configured to use it.
- **Deployed**: what each image recorded about itself in `build-info/` of the mounted data directories (what it was built from and the settings it started with, see [Build and settings records](../README.md#build-and-settings-records); the older files of an image without these records are shown as they are), which optional services are on, which Raspberry Pis have their own firmware directory (UEFI), the ui's own settings (as set and as in effect), the logs it reads, free disk space.

Every page is rendered on the server from the same data the API returns; the pages need no JavaScript. Every page and every API answer carries the instance name, so that two deployments (an everyday one and a test one, say) are not mistaken for each other.

Image: `ghcr.io/vholck/pxe-builds/ui` (tags: the commit SHA and `latest`), for linux/amd64 and linux/arm64. Built by [build-ui.yml](../.github/workflows/build-ui.yml); by hand, from the top of the repository (the Go builder image, `IMAGE_GO`, comes from [build.env](../build.env)): `set -a; . ./build.env; set +a; . build-info/settings.sh`, then `docker build $(settings_args ui-build/Dockerfile | sed 's/^/--build-arg /') -t local/pxe-ui ui-build` (BuildKit), or `docker buildx build --platform linux/amd64,linux/arm64 ...` with the same `--build-arg`. One static Go binary (standard library only) in an empty (`scratch`) image of about 14 MB.

It only reads the deployment. The one thing it writes is its own data directory: the names and notes given to machines, the boot history it has read from the logs, and its own two records (`build-info/ui/build.json` with the Go version and the commit and CI run that built the image, `build-info/ui/settings.json` with its variables as started, each beside its default; [format](../README.md#build-and-settings-records)). It has no secret among its variables.

## How it gets its data

It needs no Docker socket and runs no command in another container. It reads files, and the neighbour table of the network it shares with dnsmasq:

| Source | Mounted at | What it gives |
|---|---|---|
| dnsmasq's log, copied to a file | `/log/dnsmasq.log`, `/log/dnsmasq.log.1` | every ProxyDHCP answer (MAC, client architecture, vendor and user class, dnsmasq's tags, boot file) and every TFTP request (file, client address, sent / not found / stopped) |
| Matchbox's log, copied to a file | `/log/matchbox.log`, `/log/matchbox.log.1` | every request to Matchbox with its labels (MAC, UUID, serial, host name, domain, arch), and whether a profile was found |
| the TFTP root | `/tftp` | host scripts `ipxe/hosts/<mac>.ipxe`, `ipxe/matchbox.ipxe` (present while Matchbox is on), `build-info/`, the Pis' `<serial>/` directories |
| every mounted directory above and the ui's own | `/tftp`, `/matchbox`, `/nfs`, `/iscsi`, `/log`, `/data` | `build-info/<image>/` at its top: the image's `build.json` and `settings.json` ([format](../README.md#build-and-settings-records)), and other small files it wrote there |
| Matchbox's data directory | `/matchbox` | `groups/*.json`, `profiles/*.json`; for the boot menu also whether a file exists under `assets/`, `ignition/`, `generic/`, `cloud/` |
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
| `UI_MENU` | `1` | `/menu.ipxe` serves the [boot menu](#boot-menu) to a machine that is offered at least one system. `0`: it answers 404 to every machine, and the machine pages show what the menu would list. Give the ipxe-build stage the same value: it makes the boot script ask for the menu. |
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
| `machines.json` | One entry per MAC: name and note (given on the machine's page), Pi serial when seen, last platform and firmware, Pi model and where it came from, first and last seen, last address, last labels sent to Matchbox. |
| `history.json` | The boots of each machine (the last 50), the IP-to-MAC bindings learnt, the Pi serials, the TFTP requests, NFS clients and iSCSI connections that could not be given to a MAC, and how far each log has been read. |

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
| `/machines/<mac>` | `GET /api/v1/machines/<mac>` | One machine: what decides its boot, its host script, Matchbox's answer for it (add `?preview=0` to the API call to skip asking Matchbox), what the boot menu lists for it and why not the rest (`boot_menu`), its boots with every event. |
| `/roots` | `GET /api/v1/roots` | NFS roots and clients. |
| `/disks` | `GET /api/v1/disks` | iSCSI bases and disks. |
| `/deployed` | `GET /api/v1/deployed` | What each image recorded about itself (`images`: per image the directory it was read from, `build` and `settings` when it has those records, `notes` on a record that could not be read, the other small files in `files`), services, Pis with their own firmware directory, the ui's own settings (`ui_settings`), logs, free space. |
| | `GET /menu.ipxe?mac=<mac>&arch=<arch>&platform=<platform>` | The [boot menu](#boot-menu) of one machine as an iPXE script (plain text, not in the API envelope). 404 with `UI_MENU=0`, and for a machine that is offered no system (the body then says why, as text). |
| | `GET /api/v1/instance` | The instance: name, colour, peers, version, port, clients, whether the boot menu is on, the state of each source directory. |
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
5. when none of these is known: exactly one MAC got a ProxyDHCP answer from 60 s before to 5 s after the request. With two or more the request is not given to anyone. Nor is it when that one machine was seen at another address in those 60 s: a machine keeps its address through a boot, so the request is another host's (one that reads files while the machine boots).

The neighbour table says which machine has an address, not that the machine asked to boot. A binding known from it alone therefore starts no boot: it joins a request to a machine that is in a boot (it asked ProxyDHCP, or named itself in a path as in 3), and otherwise the request counts as not joined. So a host that only reads files from the TFTP server (monitoring, a test) is not listed as a booting machine.

A request that cannot be joined is tried again for 2 minutes of log time and then listed under its address ("Addresses without a known MAC"). Addresses change hands: each binding keeps the time it was valid, so an address reused by another machine later is joined to the right one.

### Boots and stages

A boot is the events of one MAC in time order. A new boot starts:

- after 15 minutes without an event of that machine;
- at a request of a Pi's boot ROM when the boot so far has already loaded firmware files (except bootcode.bin: a Pi 3's boot ROM loads it, and it asks DHCP again; in the firmware stage only the files from the board's own address count, see [The model of a Pi](#the-model-of-a-pi)), or more than 20 s after the last event;
- at a request of a PC's firmware, or of a Pi's U-Boot or UEFI firmware (not of iPXE), when the boot so far has already loaded iPXE, or more than 60 s after the last event;
- at a fetch of an iPXE binary (`ipxe/*.efi`, `*.kpxe`) when the boot so far has already fetched `ipxe/boot.ipxe`, or more than 60 s after the last event. The firmware fetches the binary right after its DHCP request, so this is a restart also when this server does not see the firmware's DHCP (a virtual machine whose own DHCP server names this TFTP server). The firmware's second fetch of the same binary (UEFI asks for its size first) comes before `boot.ipxe` and stays in the boot, and so does an iPXE binary that is the boot's default chain target.

A boot's address is that of its first request, replaced by the one the machine names itself in the boot: its address and MAC in one DHCP line, or its MAC in a requested path (another host's read, joined by time, can come first).

How far a boot has gone counts here by the logs only, not by the status files (see below). So the U-Boot or UEFI request that follows a Pi boot ROM's firmware files is that boot's next step, while a Pi reset from iPXE back into U-Boot or UEFI without its boot ROM (an EFI program that exits, a `reset` in U-Boot), a PC whose firmware asks again after iPXE, and a machine restarted from its OS start a new boot.

"Got to" is the furthest of these stages a boot reached:

| Stage | Seen as |
|---|---|
| ProxyDHCP answer | a `PXE(...)` answer for the MAC |
| firmware files (Pi) | the Pi firmware's files: `start*.elf`, `config.txt`, `bootcode.bin`, `fixup*.dat`, the device trees and overlays, `u-boot-rpi*.bin`, `bl31-rpi*.bin`, `RPI_EFI.fd` (from the root, `rpi/` or `<serial>/`) |
| iPXE loaded | an iPXE binary sent (`ipxe/*.efi`, `*.kpxe`), or a DHCP request with this iPXE's user class (the setting `IPXE_PRODUCT_NAME` in `build-info/ipxe/build.json`; from the older file `build-info/ipxe/product-name` when the record is missing or lacks it) |
| boot script | `ipxe/boot.ipxe` sent |
| host script or Matchbox | `ipxe/hosts/<mac>.ipxe` sent, or `ipxe/matchbox.ipxe` sent and the Matchbox request (with or without a profile) |
| chained script | the default chain target (the boot file dnsmasq names to iPXE) or another `ipxe/*.ipxe` script sent; `ipxe/menu.ipxe` sent is shown as "boot menu asked for"; a default that followed it as "default, picked in the boot menu or the ui gave no menu" (the log does not hold the ui's answer) |
| kernel, initrd or OS files fetched | other files over TFTP (kernels, initrds, `rpi/upstream/` device trees, Ignition configs), Matchbox `/assets/...` and `/ignition` requests |
| root in use | the nfs status file lists the machine's address as a client with a request in the boot's time, or the iscsi status file lists a connection to a disk that names the machine or comes from its address in the boot's time (see below) |

The status files are read as they are at each poll, the logs only up to a few seconds before it (until every DHCP request in them is complete). An NFS client's last request, and an iSCSI connection at the time its status file was written, is therefore applied only once the logs have been read up to its second, and it is shown after the log lines of that second. It also waits while a TFTP request from its address, of its second or before, waits to be joined to a machine (such a request is retried for up to 2 minutes of log time, until a later line names the machine): the request can start the boot the sighting belongs to. The status files report addresses, not what made the request (an NFS read during the firmware stages can be iPXE's own `nfs://` download), so a sighting is never a reason to start a new boot.

An iSCSI connection whose initiator or disk name carries a MAC (`<os>-<mac>`, `client-<mac>`, lower- or upper-case with hyphens as iPXE's `${mac:hexhyp}` writes it) belongs to that machine and is given to its last boot, however long after the boot it is seen: a machine runs from its disk for days. The initiator's MAC counts before the disk's; a MAC of a machine that has no boot here gives the connection to no machine.

Otherwise only the address is known, and an address can be shared (virtual machines that reach the network through the host that runs them) or change hands, so an NFS client's request or an iSCSI connection is given to one machine at most: the one whose last boot at that address was seen last, and only when it falls in that boot's time, from its start to 15 minutes after its last event (the gap after which a new boot starts).

Either way a sighting from before the boot started is an earlier one and is left out, and a boot that already shows the NFS client or the connection keeps it while the client goes on reading or the machine stays connected. Any other sighting is given to no machine and is listed under its address ("Addresses without a known MAC", with the time it was last seen).

The Roots and Disks pages name the machine of each NFS client and iSCSI connection the status files list by the same rule (the machine the record names; else the one whose last boot at the address shows it or whose time it falls in), not by whichever machine had the address last: an address can be shared or change hands, and the last machine to have it may have had it days before. A client or connection given to no machine is shown by its address.

A Matchbox `/assets/...` request has no MAC or address in Matchbox's log; it is given to the one machine Matchbox answered with a profile in the 5 minutes before, and to none when there were several. Downloads over HTTP from elsewhere (netboot.xyz, a distribution's mirror) are not seen.

The boot scripts of these images ask the TFTP server for a file under `ipxe/log/` that does not exist when something ends or fails; the request is the message. They are shown with the boot:

| Marker | Meaning |
|---|---|
| `chain-ended-leaving-ipxe` | the chain target ended without booting (netboot.xyz: "Boot from local hdd", also its choice after 5 minutes without a key; or an iPXE binary as chain target that left by itself with a failure status); iPXE leaves with a failure status and the firmware goes on with its boot order |
| `chain-target-is-this-ipxe` | the DHCP or ProxyDHCP server answered iPXE with the file iPXE itself was loaded as (it does not answer this build's user class with a script); iPXE leaves with a failure status instead of loading itself again and again |
| `matchbox-answer-not-a-script` | port 8080 of the boot server answered the Matchbox request with something that does not begin like an iPXE script (another server on that port); the answer was not run and the boot went on as without a Matchbox group |
| `menu-answer-not-a-script` | the same for the boot menu request (the ui's port): not run, the default follows |
| `chain-failed-attempt-<n>-error-<e>` | chaining the default failed, attempt n of 5, iPXE error e |
| `netbootxyz-signature-check-failed-error-<e>` | netboot.xyz's menu signature could not be checked |
| `menu-local-leaving-ipxe` | "Boot from local disk" was picked in the [boot menu](#boot-menu); iPXE leaves with a failure status and the firmware goes on with its boot order |
| `local-disk-leaving-ipxe` | the machine's host script or Matchbox profile ran `ipxe/local.ipxe`: sent to its local disk, iPXE leaves the same way |
| `menu-chose-<id>` | the entry `<id>` was picked in the [boot menu](#boot-menu) |
| `menu-entry-failed-error-<e>` | the picked entry did not start, iPXE error e; the menu is shown again |
| `fcos-failed-<version>`, `fcos-no-extra-initrd-<version>`, `fcos-no-tree-<file>` | Fedora CoreOS boot of the coreos image failed, found no extra initrd, found no device tree |

### Platform and firmware

| Platform | Recognised by |
|---|---|
| x86 BIOS | client architecture 0 without dnsmasq's tag `pi`; `ipxe.kpxe` or `undionly.kpxe` |
| x86-64 UEFI | client architecture 7 or 9; `snponly-x86_64.efi` |
| arm64 UEFI | client architecture 11 without the tag `pi` |
| Raspberry Pi | dnsmasq's tag `pi` (by what the boot code sends, or by MAC prefix) |
| Pi model | the firmware files it loads: `start4.elf`, `bcm2711`, `rpi4` = Pi 4; `bootcode.bin`, `start.elf`, `bcm2710`/`bcm2837`, `rpi3` = Pi 3; `bcm2712`, `rpi5` = Pi 5. See [The model of a Pi](#the-model-of-a-pi) for which files count |
| Pi under U-Boot | `u-boot-rpi*.bin` sent, `ipxe/snponly-arm64-rpi.efi` sent (U-Boot's fixed file name), or a DHCP request with the plain vendor class `PXEClient` after the boot ROM |
| Pi under UEFI | `RPI_EFI.fd` sent, a DHCP request with client architecture 11 from a Pi that is not iPXE, or `ipxe/snponly-arm64.efi` sent to a Pi |

### The model of a Pi

A MAC address is one board, so a Pi's model cannot change from one boot to the next; but a file can be joined to the wrong machine (another host's read, joined by time) or be rightly joined and name another model (a script that fetches another board's file). So the model is taken from the board's own firmware stage only:

| Where the file name with a model comes from | The model |
|---|---|
| the firmware stage: after the Pi boot ROM's DHCP request (also the second one of a Pi 3's `bootcode.bin`), before the next request of U-Boot, the UEFI firmware or iPXE and before iPXE is sent; the first such file from the board's own address (below) decides | the boot's model; the machine's model once the stage has ended. A later boot with a firmware stage replaces it (the newest wins) |
| anywhere else in a boot, while the machine's firmware stage has never given a model | a guess, shown as "model guessed from a file name". The [boot menu](#boot-menu) does not use it: the machine counts as a Pi whose model is not known. A firmware stage replaces it; a guess never replaces a model from firmware |

The board's own address: in the seconds after a boot ROM's DHCP request any host's TFTP request can be joined to the board by time, and at a board's first boot (or once its address is forgotten) nothing says yet which address is the board's, so the order of the requests cannot decide. The address is the one the machine names itself during the boot (its address and MAC in one DHCP line, its MAC in a path, its serial's folder, the neighbour table; the newest); until it has done so, the one address that read in the stage, and none when two addresses did (the other's requests joined by time, or refused to the board as another host's). So with another host reading in those seconds, the stage gives the model only once the machine has named its address, usually with iPXE's first requests; until then the boot shows no model from firmware (or the one from an earlier boot) and the machine keeps the one it had. The other host's requests that were joined by time stay events of the boot.

A boot without a firmware stage of its own (a Pi restarted by its OS that comes back seen from U-Boot or UEFI on, or one that loads its firmware from its SD card) shows the machine's model from firmware, marked "model from an earlier boot". `machines.json` and the boots in `history.json` keep where the model came from (`pi_model_from`: `firmware`, `file name`, `earlier boot`); a model saved without it counts as from firmware.

The Deployed page also shows each `<serial>/` directory in the TFTP root: made by the [rpi-uefi](../rpi-uefi-build/) stage (marker file `.rpi-uefi-stage` with the model; build time: the latest `built` of the model's components in `build-info/rpi-uefi/build.json`, or from `<model>-uefi.txt` in the directory when the record is missing or has none) or by hand (UEFI when it holds `RPI_EFI.fd`, U-Boot when it holds `u-boot*.bin`).

## What decides a machine's boot

In the order of `ipxe/boot.ipxe` of [ipxe-build](../ipxe-build/):

1. the host script `ipxe/hosts/<mac>.ipxe` in the TFTP root, when it exists (if it fails or returns, the boot goes on with step 2);
2. with Matchbox on, the group Matchbox matches for the machine's labels, and its profile;
3. with the [boot menu](#boot-menu) on (`ipxe/menu.ipxe` in the TFTP root, `UI_MENU` not `0` here) and at least one system offered to the machine, the menu: what is picked in it, and the default when no key is pressed;
4. otherwise the default, `IPXE_CHAIN_URI` (shown as the boot file dnsmasq last named to iPXE).

The labels are those of the machine's last request to Matchbox (`mac`, `uuid`, `serial`, `hostname`, `domain`, `arch`, as `ipxe/matchbox.ipxe` sends them; other labels are left out, and the request of a [boot menu](#boot-menu) entry is not counted at all). For a machine that never asked Matchbox only its MAC and the `arch` of its platform are known; the page says so, since a group that selects on other labels may match it as well.

The group is chosen with Matchbox's own rule, taken from its source (`storagepb/group.go`, `server/server.go`, `http/parse.go`, `storage/filestore.go`): a group matches when every selector is among the labels with exactly the same value (a `mac` selector and the `mac` label both normalised to lower case with colons; other values compared as they are, case included); a group without selectors matches everything; groups with more selectors are tried first, and among the same number the one whose sorted `key=value` list is the greater string; the first match wins, and when its profile (`profiles/<id>.json`) is missing Matchbox answers 404 and tries no other group. The machine page also shows what Matchbox itself answers (`GET /ipxe` with the same labels and `ui_preview=1`, which this ui leaves out when it reads Matchbox's log; the request changes nothing in Matchbox).

## Boot menu

Unless `UI_MENU=0` the ui answers `GET /menu.ipxe` with an iPXE menu of the systems this deployment can boot on the machine that asks. A machine that is offered nothing gets no menu (404), so a deployment without offers boots as it did before. The script is made for each request from the files the ui already reads, so it is never out of date, and nothing is written into the deployment. A machine with a host script or a Matchbox group of its own never asks for it: those are tried first, as before.

The ui only serves the script; a boot script has to chain it. Unless `UI_MENU=0` the stage of [ipxe-build](../ipxe-build/README.md#the-boot-menu) writes `ipxe/menu.ipxe` for that, and its `ipxe/boot.ipxe` chains it after the host script and Matchbox and goes on with the default when the ui gives no script. Give both the same `UI_MENU` and `UI_PORT`. The line that asks:

```
chain --autofree --timeout 3000 http://${next-server}:8082/menu.ipxe?mac=${netX/mac:hexhyp}&arch=${buildarch:uristring}&platform=${platform:uristring}
```

### What makes a system an entry

A Matchbox group whose only selector is `menu`. The group is the offer; nothing is offered that nobody wrote a group for.

```json
{
  "id": "menu-debian-nfs-shared-aarch64",
  "name": "Debian 13, shared read-only root on NFS, changes in RAM",
  "profile": "debian-nfs-shared-aarch64",
  "selector": { "menu": "debian-nfs-shared-aarch64" },
  "metadata": {
    "menu": { "arch": ["arm64"], "section": "live", "erases_disk": false }
  }
}
```

| Field | Meaning | Rule |
|---|---|---|
| `selector.menu` | Makes the group an offer; the value is what the menu entry asks Matchbox for (`/ipxe?menu=<value>`). | The only selector. A group with `menu` and another selector is listed as not offered. 1 to 64 letters, digits, dots, hyphens or underscores. |
| `name` | The menu line. | Printable ASCII is shown as it is, anything else as `?`; cut at 72 characters. Without a name: the profile's name, then the group's id. |
| `metadata.menu.arch` | The architectures it fits: `x86_64`, `arm64`. | Required. An offer without it is offered to nobody (never guessed). An x86 machine under BIOS counts as `x86_64`. |
| `metadata.menu.models` | The Raspberry Pi models it is limited to: `rpi3`, `rpi4`, `rpi5`. | Optional. Left out: every machine of the architecture. |
| `metadata.menu.firmware` | The firmware it is limited to: `bios`, `uefi`, `uboot`. | Optional. Left out: every firmware. |
| `metadata.menu.section` | The heading it is listed under, as one of three kinds: `live` (runs from RAM or from a shared read-only root; nothing is kept), `own` (the machine's own system, kept on the server: its own NFS root or iSCSI disk), `installer` (an installer that asks before it changes a disk). The menu prints the heading for the kind, the same words on every machine, in this order: live systems, own systems, entries without a section ("Systems of this server"), installers. | Optional. Any other text is printed as a heading of your own, after the entries without a section. Say what the entry does to the machine, not which hardware it is for: `models` and `arch` already keep an entry away from machines it does not fit. |
| `metadata.menu.erases_disk` | `true`: the system installs onto a disk of the machine. | Such an entry is listed in its own section at the bottom, asks for the word `yes` before anything is loaded, and is never the entry the timeout picks. |

Matchbox ignores `metadata.menu` (it passes a group's metadata to the profile's templates).

### Which offers a machine gets

An offer is listed when all of this holds; otherwise the machine's page and a comment at the end of the script say which part does not (for an offer that does not fit the machine, only that):

| Check | How |
|---|---|
| It fits the machine | `arch`, `models` and `firmware` of the offer against the machine. The architecture and a PC's firmware are what iPXE says in the request (`arch=${buildarch}`, `platform=${platform}`). A Pi's model and firmware cannot be told by iPXE: they come from the boots the ui saw (the model from the firmware files the Pi loaded, see [The model of a Pi](#the-model-of-a-pi)). A Pi whose model or firmware is not known, or whose model is only guessed from a file name, gets only the offers that are not limited by it. |
| Matchbox is on and the profile exists | `profiles/<profile>.json` with an `id`. |
| The profile's templates exist | `ignition_id`, `generic_id`, `cloud_id` as files in `ignition/`, `generic/`, `cloud/` of Matchbox's data directory. |
| What it loads from this server is there | `http://${next-server}:8080/assets/...` as a file under Matchbox's `assets/`; `tftp://${next-server}/...` as a file in the TFTP root (a path with an iPXE variable, such as the device tree the firmware names, cannot be checked and is not). What it loads from elsewhere is not checked. |
| Its NFS roots and iSCSI disks exist, and the service runs | The roots and disks the profile names (see [Configured and observed](#configured-and-observed)) are in the service's `status.json`, and that file is no older than 2 minutes. A root or disk named after the machine (`rw/debian-${mac:hexhyp}`) is the machine's own: the offer appears for a machine once its root or disk has been made. |
| Matchbox would answer the entry with this group | By Matchbox's rule (below) for the labels the entry sends. |
| Template addresses reach the offer | A profile that fetches `/ignition?...`, `/generic?...`, `/cloud?...` or `/metadata?...` from Matchbox names labels in that address, and Matchbox picks the group by them again. A machine booted from the menu has no group of its own, so `?mac=${mac:hexhyp}` alone gets 404 there. Every entry sets the iPXE variable `${menu_id}` to its id first, so a profile that writes `?mac=${mac:hexhyp}&menu=${menu_id}` works from the menu and, unchanged, for a machine with a group of its own (see below). Where the address is a kernel argument, the booted system must take an `&` in it: Alpine's init reads the command line as shell text and cuts the address there, so for Alpine write it in single quotes (`ssh_key='http://...&menu=${menu_id}'`); Ignition's `ignition.config.url=` takes it as it is (both tried in x86-64 VMs). |

### The script

Sections of offers, then `Other` (the deployment's default, an iPXE shell, the local disk), then the installers that erase a disk. The preselected entry is the deployment's default, and without a key it is picked after 30 seconds: the menu delays what the machine did before, it does not change it.

A picked offer chains `http://${next-server}:8080/ipxe?menu=<id>&hwaddr=<mac>&uuid=...&serial=...&hostname=...&domain=...&arch=...`: the labels a boot script sends to Matchbox, except that the MAC goes as `hwaddr`. A group that selects the machine by `mac` and an offer therefore never match the same request. Before it chains, the entry sets `${menu_id}` to its id, for the profile's own requests to Matchbox: with `&menu=${menu_id}` in a template address the request carries both `mac` and `menu`, the offer and a group that selects by `mac` both match, and Matchbox takes the offer (of two groups with one selector each it takes the one whose `key=value` is the greater string, and `menu=` is greater than `mac=`). Booted through the machine's own group the variable is not set, the address ends in `&menu=`, and no offer matches an empty value. The ui shows such a request in the machine's boot ("boot menu entry `<id>`") and does not take its labels for the machine's own.

How the script ends, for the script that chained it:

| Picked | The script | The caller should |
|---|---|---|
| an offer | does not return when the system boots; when it fails, it says so, asks the TFTP server for `ipxe/log/menu-entry-failed-error-<e>` and shows the menu again | nothing |
| the default, or no key for 30 s | sets `${menu_choice}` to `default` and exits with success | go on with its default (`IPXE_CHAIN_URI`) |
| the local disk | sets `${menu_choice}` to `local` and exits with status 1 | leave iPXE with a failure status, so that the firmware goes on with its boot order |

`mac` may be left out of the request (a menu for "any machine of that architecture"; offers that need the machine's own root or disk are then left out). For trying by hand, `model=rpi4` and `firmware=uboot` fill in what the ui does not know about the machine:

```sh
curl 'http://<server>:8082/menu.ipxe?arch=arm64&model=rpi5&firmware=uefi'
```

Who may ask is decided by `UI_CLIENTS`, as for the pages. The script names systems and files, no secrets.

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

The program is this repository's own. The Go builder image is pinned by digest (`IMAGE_GO` in [build.env](../build.env), used by the [Dockerfile](Dockerfile) and by [build-ui.yml](../.github/workflows/build-ui.yml)); see [UPSTREAM.md](../UPSTREAM.md#pinned-versions).

## Tests

```sh
. ./build.env   # from the top of the repository: IMAGE_GO, the pinned Go image
docker run --rm -v "$PWD/ui-build:/src" -w /src "$IMAGE_GO" go test ./...
```

The tests use invented MAC addresses, serials and addresses. They cover the parsing of both kinds of dnsmasq lines and of Matchbox's log, the year of syslog times, both kinds of log rotation, joining requests to MACs (neighbour table, port 4011, file names, Pi serials, time, an ambiguous time, a reused address), boots and stages of an x86 BIOS, an x86-64 UEFI, a Pi 4 under U-Boot, a Pi 5 under UEFI and a Pi 3, a Pi's model (from its firmware stage, kept through a boot without one, a file name only as a guess the menu does not use, another host's reads in the firmware stage of a Pi 3, Pi 4 and Pi 5 at its first boot, before and among the board's own files, with the log read at once and as it is written), Matchbox's group rule, the boot menu (which offers each of x86 BIOS, x86-64 UEFI, Pi 3, Pi 4 and Pi 5 under U-Boot and under UEFI and an arm64 machine that is not a Pi gets, the reason for each offer left out, the script, a boot through an entry in the logs), the name form, `UI_CLIENTS`, `UI_HIDE_MACS`, and that the program never writes to the deployment (a check of the code, and a run of every page that compares every file before and after).
