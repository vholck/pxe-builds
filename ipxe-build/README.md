# ipxe-build

Builds iPXE for every kind of client and packages it, with the boot scripts and a `dnsmasq.conf` template, into the `ipxe-build` image. When the image runs, it copies the files into the TFTP root mounted at `/out` and renders `dnsmasq.conf` with your addresses into `/config`.

| File | For |
|---|---|
| `ipxe.kpxe` | x86 BIOS PXE (default): iPXE's own network drivers, the card's PXE ROM as fallback |
| `undionly.kpxe` | x86 BIOS PXE through the card's PXE ROM only, for cards whose iPXE driver fails |
| `snponly-x86_64.efi` | x86-64 UEFI |
| `snponly-arm64.efi` | arm64 UEFI, including a Pi under the UEFI firmware |
| `snponly-arm64-rpi.efi` | every Pi under U-Boot: the same program as `snponly-arm64.efi`, under the file name compiled into U-Boot |

Boot scripts: [autoexec.ipxe](autoexec.ipxe) (embedded), [tftp/ipxe/boot.ipxe](tftp/ipxe/boot.ipxe) (per-machine script, Matchbox, the boot menu, then the default), [tftp/ipxe/netbootxyz.ipxe](tftp/ipxe/netbootxyz.ipxe). Every difference from upstream iPXE is in the iPXE section of [UPSTREAM.md](../UPSTREAM.md).

## Build settings

Set in [build.env](../build.env), the only file that gives them a value (the build stops and names any it is not given); CI reads it when it builds the image. A push that changes one rebuilds the image. The values in use are in build.env; this table says what each one does.

| Variable | Purpose |
|---|---|
| `IPXE_REF` | iPXE commit to build |
| `IPXE_PRODUCT_NAME` | User-class the binaries send, which dnsmasq matches to tell this iPXE from ROM/stock iPXE; also the banner name |
| `IPXE_KEYBOARD_MAP` | Keyboard layout (iPXE's default is `us`). Under UEFI and U-Boot, keys typed over serial reach iPXE through the firmware console like keyboard keys, so the layout applies to them too: with `se`, a `}` typed on a serial terminal arrived as `^`. `us` leaves serial input and automation intact; another layout suits a physical keyboard of that layout but corrupts some symbols typed over serial |
| `IPXE_ON_FAILURE` | What iPXE does when DHCP or the chain fails: `reboot`, or `shell` for debugging |
| `IPXE_IPV6` | `0`: iPXE configures IPv4 only (`ifconf --configurator dhcp`). `1`: it also configures IPv6 (`dhcp`); on a LAN with no IPv6 router that adds about 4 s to every boot, the time iPXE waits for a router advertisement. IPv6 stays compiled in either way, so a script can still run `ifconf --configurator ipv6` |
| `IPXE_SERIAL_CONSOLE` | Which builds write to the serial port themselves (COM1 on x86). Every build also prints through the firmware console, which goes to serial wherever the firmware redirects its console. `bios`: BIOS builds only; UEFI builds rely on the firmware's redirection, as upstream does. `efi`: UEFI builds only, for a site whose BIOS machines redirect their console and whose UEFI machines do not. `all`: every build, for a UEFI PC with a serial cable but no console redirection; firmware that does redirect to the same port then shows every character twice, and the firmware and iPXE both read keys from the one UART. `off`: none; only the firmware console. EFI builds take the port from the firmware's ACPI SPCR table and drive only 16550-type UARTs: the Pis' consoles (PL011, mini UART) are not, so the setting does not change the Pis; an arm64 server with a 16550 console is treated like x86 UEFI |
| `IPXE_TRUST_NETBOOTXYZ` | `1`: iPXE trusts iPXE's root CA and the netboot.xyz CA ([certs/](certs/), pinned by SHA-256 fingerprint in [build-ipxe.sh](build-ipxe.sh)), the same two netboot.xyz's own iPXE trusts. netboot.xyz signs its menu scripts with that CA and checks the signatures by default; without it every submenu fails with `Could not verify: Permission denied`. iPXE has one trust list for signatures and HTTPS, so the netboot.xyz CA is also trusted for HTTPS. The explicit list also stops a DHCP server or script from replacing the trusted roots at run time. `0`: upstream, iPXE's root CA only. See "netboot.xyz signatures" below |
| `IPXE_TLS_MAX` | Highest TLS version iPXE offers for HTTPS: `1.3` (upstream's default) or `1.2`. Up to iPXE `9261ebe` TLS 1.3 failed with the Flatcar, Alpine, Debian and NixOS download servers; since `b847e5f` all work (tested 2026-11-25). `1.2` is a fallback for a server that still fails |
| `IPXE_DEBUG` | iPXE debug subsystems to compile in, e.g. `x509:3,tls:3` (names match `.c` files in the [iPXE source tree](https://github.com/ipxe/ipxe/tree/master/src); the number is verbosity 1-3). See [iPXE debug builds](https://ipxe.org/download#debug_builds) |
| `IPXE_BUILD_TAG` | Optional suffix in the version string |
| `BUILD_EXTRA_IPXE_ARTIFACTS` | `1` also builds `ipxe.pxe`, `ipxe.lkrn`, full-driver and SNP EFI variants |
| `BUILD_OPTIONAL_IPXE_MEDIA` | `1` also builds `ipxe.iso` and `ipxe.usb` |

## Compiled-in iPXE features

Source patches applied before the build: [patches/](patches/README.md) (an `fdt`-loaded device tree gets the firmware's MAC address, console choice and, under U-Boot, all of its fixups; the `ntp` command takes a `--timeout`).

Enabled in `config/local/` by [build-ipxe.sh](build-ipxe.sh):

| Define / option | What it enables |
|---|---|
| `DOWNLOAD_PROTO_HTTPS` | HTTPS download support |
| `DOWNLOAD_PROTO_FTP` | FTP download support |
| `DOWNLOAD_PROTO_NFS` | NFS boot support |
| `DOWNLOAD_PROTO_FILE` | `file://` URI scheme — load from local filesystem |
| `IMAGE_TRUST_CMD` | `imgverify` command — required by netboot.xyz image verification |
| `IMAGE_GZIP` | Boot gzip-compressed images |
| `IMAGE_ZLIB` | Boot zlib-compressed images |
| `PING_CMD` | `ping` command for script debugging |
| `NSLOOKUP_CMD` | `nslookup` command for DNS debugging |
| `NTP_CMD` | `ntp` command — sync clock before certificate validation (see [The clock](#the-clock)) |
| `REBOOT_CMD` | `reboot` command in iPXE scripts |
| `POWEROFF_CMD` | `poweroff` command in iPXE scripts |
| `VLAN_CMD` | VLAN tagging support |
| `DIGEST_CMD` | `digest` command — used alongside `imgverify` by netboot.xyz |
| `COLOUR_CMD` | `colour` and `cpair` commands — a script can set the menu's colours; a test can paint the screen a known colour from the iPXE shell and compare what the display shows |
| `CONSOLE_SERIAL` | iPXE's own serial console: BIOS builds only by default (setting `IPXE_SERIAL_CONSOLE`) |
| `#undef OCSP_CHECK` | Disables OCSP certificate revocation checks — avoids boot failures when OCSP servers are unreachable |

## The clock

iPXE needs the time for one thing: a certificate is accepted only between its validity dates (with a margin of 12.5 hours). That covers every `https://` download and `imgverify`; TFTP, HTTP, NFS and iSCSI work without it. A machine without a clock (a Raspberry Pi; a PC with an empty battery) starts in 1970, at the date its firmware was built, or at some other wrong date. When that date is outside a certificate's validity, the HTTPS download fails with `Permission denied`. So the embedded script asks a time server right after DHCP. It asks these in turn until one answers:

1. the time server your DHCP server names (option 42; iPXE asks for it in every DHCP request; its first address is used). It needs no DNS, and on a network without internet access it is the only one that can answer.
2. `time.cloudflare.com`, then `time.google.com`: each is one service on many machines behind fixed (anycast) addresses.
3. `pool.ntp.org`, last: volunteers' servers, other ones at every lookup, and now and then one that does not answer.

A server that does not answer costs its whole wait on every boot, and iPXE asks one address per name. Upstream's `ntp` command has no option for the wait: it sends its request at 0, 1, 3 and 7 s and gives up at 15 s. The builds here add one ([patches/0005](patches/README.md)), `ntp --timeout <milliseconds> <server>`, and the embedded script gives each server 3 s, the lookup of its name included (`Could not get time and date: Connection timed out`). That leaves room for the second request, at 1 s, when the first one is lost. In your own scripts `ntp` without the option waits 15 s as before.

| Network | Time lost before the first download |
|---|---|
| the first server asked answers | none (0.1 s) |
| option 42 names a server that does not answer | 3 s per boot: correct the option or remove it |
| no way to the internet, DNS answers, no option 42 | 9 s if time requests are dropped; 0.2 s when the DNS server refuses the names |
| no way to the internet, DNS does not answer, no option 42 | 9 s |
| no way to the internet, and option 42 names a server that does not answer | 12 s |

Measured in QEMU (2026-12-23, x86 BIOS, `ipxe.kpxe`), from the end of DHCP to the next script.

With no answer at all the boot goes on with the clock as it is. On a network without internet access, name a local time server in DHCP option 42. A ProxyDHCP server can send the option as well (dnsmasq: `dhcp-option-pxe=42,<address>`; its plain `dhcp-option` is not sent in ProxyDHCP answers). netboot.xyz's own menu asks once more (`0.pool.ntp.org`, in its `menu.ipxe`), which these settings do not change. **Ctrl-C** ends the wait for the server being asked.

## The boot menu

Unless `UI_MENU=0` the stage writes `ipxe/menu.ipxe`, and `boot.ipxe` chains it for every machine that has no script of its own in `ipxe/hosts/` and no Matchbox group: it asks the [ui](../ui-build/README.md#boot-menu) service on `UI_PORT` of the boot server for the menu of that machine (the systems the deployment can boot on it, then the default `IPXE_CHAIN_URI`, an iPXE shell and the local disk). The menu is a stop on the way to the default, not a replacement for it:

| What happens | Then |
|---|---|
| No key is pressed for 30 s, or the default is picked | `IPXE_CHAIN_URI` runs, as without the menu |
| A system is picked | it boots; if it fails, the menu says so and comes back |
| The local disk is picked | iPXE is left with a failure status and the firmware goes on with its boot order; the dnsmasq log shows a request for `ipxe/log/menu-local-leaving-ipxe` |
| The ui has no system to offer the machine (no Matchbox group with a `menu` selector fits it) | it answers 404: no menu is shown, `IPXE_CHAIN_URI` runs |
| The ui is not running (`UI_ENABLED` is not `1`, or stopped) | the connection is refused at once; `IPXE_CHAIN_URI` runs |
| The ui does not answer | given up after 3 s; `IPXE_CHAIN_URI` runs |
| Something else answers on that port with a file that is not an iPXE script (a web page, for example) | it is not run; the dnsmasq log shows a request for `ipxe/log/menu-answer-not-a-script`; `IPXE_CHAIN_URI` runs |
| `UI_MENU=0` | `ipxe/menu.ipxe` does not exist, no machine asks the ui; `IPXE_CHAIN_URI` runs |

So a deployment without menu groups, or without the ui, boots exactly as before; with them, an unattended machine reaches the default 30 s later.

The answers of the ui and of Matchbox (`ipxe/matchbox.ipxe`, port 8080) are checked before they are run: both scripts fetch the answer and run it only when it begins like an iPXE script. Under BIOS iPXE runs a file of no other known type as a PXE program, so a web page from another server on one of these ports would be run as code and hang the machine (UEFI builds refuse it). iPXE has no command that tests an image's type; the scripts put the answer's bytes in a setting with `imgset` and compare the first four (`#!ip`), which is as far as a script can look. For a Matchbox answer that fails the check the dnsmasq log shows a request for `ipxe/log/matchbox-answer-not-a-script`, and the boot goes on as for a machine without a Matchbox group.

## Sending a machine to its local disk

`ipxe/local.ipxe` makes `boot.ipxe` leave iPXE with a failure status, so that the firmware goes on with its boot order (the dnsmasq log shows a request for `ipxe/log/local-disk-leaving-ipxe`). Use it for a machine that is installed and should start from its disk although it still asks the network first:

- from a host script `ipxe/hosts/<mac>.ipxe`: `chain tftp://${next-server}/ipxe/local.ipxe`
- from Matchbox, as a profile that a group gives to a machine: `"boot": { "kernel": "tftp://${next-server}/ipxe/local.ipxe" }` (Matchbox writes `kernel <address>` and `boot`; iPXE runs a script it is told to boot)

Such a machine never gets to the menu or the default.

## Records

The image writes the two [build and settings records](../README.md#build-and-settings-records) into `build-info/ipxe/` of the TFTP root, beside the older one-fact files (`ipxe-commit`, `patches`, `product-name`, ...), which stay:

- `build.json` is written when iPXE is built and is copied like every other published file (it is in the manifest `published-files`). Its one component, `iPXE`, has the commit built, the version iPXE derives from the nearest tag, the patches of [patches/](patches/) in the order applied, and as options what `config/local/` and the make arguments change from upstream's defaults (the table above, the keyboard map, TLS version, serial console, product name, version label, embedded script, trusted roots, debug, `NAP_NULL` of the `-rpi` builds). Its settings are the build settings above, except `IPXE_REF`, which is the component's commit.
- `settings.json` is written by the container at every start, after its defaults and checks, and replaced at the next. It is not shipped and not in the manifest, so the cleanup never deletes it. A failure to write it is logged and never stops the stage.

| Setting | Default | Recorded |
|---|---|---|
| `PXE_LAN_IP`, `LAN_GATEWAY`, `LAN_NETMASK` | none (required) | as given |
| `IPXE_CHAIN_URI` | none (required) | as used: a bare netboot.xyz address is recorded as the wrapper it is replaced by, with the given value in `effect` |
| `MATCHBOX_ENABLED` | `0` | `1` or `0`; a value that is neither is recorded as `0`, with the given value in `effect` |
| `UI_MENU` | `1` | `1` or `0`; a value that is neither is recorded as `1`, with the given value in `effect` |
| `UI_PORT` | `8082` | the port the boot menu is asked for on; a value that is not a number is recorded as `8082` |
| `IPXE_BIOS_FILE` | `ipxe.kpxe` | the file BIOS clients get; a value that is neither file is recorded as `ipxe.kpxe`, with the given value in `effect` |
| `IPXE_BIOS_UNDI_MACS` | _(empty)_ | the valid MAC addresses, lower case with colons, and their count in `effect` (with the number of entries ignored) |
| `PUID`, `PGID` | `500` | as given |

At every start the image takes the user class it writes into `dnsmasq.conf` from the setting `IPXE_PRODUCT_NAME` of `build.json`, and the version label it logs from the option `VERSION_EXTRA` of its `iPXE` component; the files `product-name` and `version.extra` are read only when `build.json` is missing or lacks the value (an image from before the records), and the start fails when neither names a user class.

`IPXE_BIOS_UNDI_MACS` is recorded with its value: the MAC addresses of your machines, your own setting on your own server. `build-info/` is in the TFTP root, so any machine that can reach the TFTP server can read them.

The workflow checks `build.json` with [check.sh](../build-info/check.sh), including that it lists exactly the patches in `patches/`. To build the image by hand, from the top of the repository, with the settings of [build.env](../build.env) (the build fails, naming them, when one is not given):

```sh
set -a; . ./build.env; set +a; . build-info/settings.sh
docker build $(settings_args ipxe-build/Dockerfile | sed 's/^/--build-arg /') \
  --build-context build-info=build-info -t local/ipxe-build ipxe-build
```

`record.sh` and `settings.sh` come from [build-info/](../build-info/).

## netboot.xyz CA

netboot.xyz signs its menu scripts with its own CA, and this iPXE trusts it (`IPXE_TRUST_NETBOOTXYZ=1`). When netboot.xyz changes its CA, [netbootxyz.ipxe](tftp/ipxe/netbootxyz.ipxe) says so on screen before the menu. To fix it for good: take the CA certificate from any signature file (`curl -s http://boot.netboot.xyz/sigs/menu.ipxe.sig | openssl pkcs7 -inform DER -print_certs`, the block with `subject=... CN=netboot.xyz CA`), check that its SHA-256 fingerprint appears in netboot.xyz's current release binary (for example `netboot.xyz-snponly.efi`), save it as `ipxe-build/certs/ca-netboot-xyz.crt`, set the new fingerprint as `FP_NETBOOT_XYZ` in `ipxe-build/build-ipxe.sh`, and push. The current CA is valid until 2035-11-15.
