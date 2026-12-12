# build-info

The tools for the records every image writes about itself, `build-info/<image>/build.json` and `build-info/<image>/settings.json`. The format is in the [README of the repository](../README.md#build-and-settings-records).

| File | What it is |
|---|---|
| [record.sh](record.sh) | Functions for a build or start script to write the two records. Plain `sh` (also busybox), needs `jq` |
| [check.sh](check.sh) | Checks records against the format. Needs `jq` |
| [test.sh](test.sh) | Tests of both; CI runs it ([lint.yml](../.github/workflows/lint.yml)) |
| [settings.sh](settings.sh) | `require_settings` for a build script or Dockerfile step: stops the build, naming every [build.env](../build.env) setting it needs that was not given (an empty value counts as given). `settings_args` and `settings_required` print the settings a Dockerfile takes as `ARG` and a build script requires, which CI and builds by hand pass by name. Plain `sh` |

## Writing a record

An image's Dockerfile takes `record.sh` from this directory as a named build context (`docker build --build-context build-info=build-info ...`, `COPY --from=build-info record.sh /record.sh`) and installs `jq`.

In the build script:

```sh
. /record.sh
record_begin rpi-uboot
record_component "U-Boot" for="rpi3 rpi4" source=https://github.com/u-boot/u-boot \
    version="$UBOOT_VERSION" commit="$(git -C u-boot rev-parse HEAD)" built="$(record_now)"
for p in patches/*.patch; do
    git -C u-boot apply "$PWD/$p"
    record_patch "${p#patches/}"          # in the loop that applies them
done
record_option CONFIG_EXAMPLE y
record_setting CONSOLE_MAIN "$CONSOLE_MAIN" serial
record_write_build /out/build-info/rpi-uboot
```

`record_write_build` takes `built_by` from the environment: `BUILT_BY_REPOSITORY`, `BUILT_BY_COMMIT` and `BUILT_BY_RUN`. In a GitHub workflow:

```yaml
env:
  BUILT_BY_REPOSITORY: ${{ github.server_url }}/${{ github.repository }}
  BUILT_BY_COMMIT: ${{ github.sha }}
  BUILT_BY_RUN: ${{ github.server_url }}/${{ github.repository }}/actions/runs/${{ github.run_id }}
```

Without them the record says `"unknown"` and `"by hand"`.

In the script that runs when the container starts, after its own defaults and checks:

```sh
. /record.sh
record_begin rpi-uefi
record_setting RPI4_UEFI_SERIALS "$RPI4_UEFI_SERIALS" "" "$count Pi 4 boot UEFI"
record_setting PUID "$PUID" 1000
record_secret SMB_PASSWORD "${SMB_PASSWORD:-}"     # records only whether it is set
record_write_settings /tftp/build-info/rpi-uefi
```

| Function | Does |
|---|---|
| `record_begin IMAGE` | starts the records of an image |
| `record_component NAME [for="MODEL ..."] [source=URL] [version=V] [commit=C] [built=TIME]` | adds a component without patches and options; an empty value leaves the field out |
| `record_patch FILE...` | adds patches to the component added last, in this order |
| `record_option NAME VALUE` | adds a build option to the component added last |
| `record_setting NAME VALUE DEFAULT [EFFECT]` | adds a setting |
| `record_secret NAME VALUE` | adds a secret: only whether `VALUE` is empty is recorded |
| `record_write_build DIR` | writes `DIR/build.json` |
| `record_install_build FILE DIR` | copies a `build.json` written at build time (`FILE`, inside the image) to `DIR/build.json` |
| `record_write_settings DIR` | writes `DIR/settings.json` with the time now as `started` |
| `record_save_components FILE` | writes the components added so far to `FILE` (a JSON list) |
| `record_join_components FILE...` | adds the components saved in each `FILE`; components that differ only in `for` become one with the models of both |
| `record_now` | prints the time now in the records' form |

A build that runs in parts, such as one Pi model after the other where a model already built is skipped, saves each model's components beside that model's output and joins them when it writes the record, so that a model built in an earlier run is in the record too ([rpi-uboot-build](../rpi-uboot-build/build.sh), [rpi-uefi-build](../rpi-uefi-build/build.sh)):

```sh
record_begin rpi-uboot
record_component "U-Boot" for=rpi4 ...
record_save_components /out/generic-rpi4/record-components.json     # with the model's other output
# ... at the end, for every model that is built:
record_begin rpi-uboot
record_join_components /out/generic-rpi3/record-components.json /out/generic-rpi4/record-components.json
record_write_build /out/tftp/build-info/rpi-uboot
```

An image that is a service has no build output to put the record in. Its Dockerfile writes `build.json` into the image (`record_write_build /build-info`), and its start script copies it to the data directory and writes the settings beside it, as [nfs-build](../nfs-build/) does:

```sh
write_records() (
  . /record.sh
  RECORD_OWNER="$PUID:$PGID"            # owner of the files and of a directory it has to make
  record_begin nfs
  record_install_build /build-info/build.json "$DATA/build-info/nfs"
  record_setting NFS_ENABLED "${NFS_ENABLED:-0}" 0
  record_write_settings "$DATA/build-info/nfs"
)
write_records || echo "[nfs] could not write the records" >&2      # never stops the service
```

Every function returns non-zero when it fails, so a script under `set -e` stops instead of writing half a record. A file is written under another name and renamed, so a reader never sees half of one.

A program that has no shell tools to spare (an unchanged upstream image) can write its one-component record with `printf`:

```sh
printf '{"format":1,"image":"dnsmasq","built_by":{"repository":"unknown","commit":"unknown","run":"by hand"},"components":[{"name":"dnsmasq","version":"%s","patches":[],"options":[]}]}\n' \
    "$(dnsmasq --version | sed -n '1s/.*version \([^ ]*\).*/\1/p')" > /log/build-info/dnsmasq/build.json
```

## Checking a record

```sh
sh build-info/check.sh out/tftp/build-info/rpi-uboot/build.json out/tftp/build-info/rpi-uboot/settings.json
```

It prints one line per fault and ends with status 1 when a record does not fit. A file named `settings.json` is checked as a settings record, every other file as a build record.

`--patches` also compares a component's `patches` with the patch files in the repository, so that a patch that was not applied (or not recorded) fails the build:

```sh
sh build-info/check.sh \
    --patches 'U-Boot@rpi4=rpi-uboot-build/patches:.' \
    --patches 'U-Boot@rpi5=rpi-uboot-build/patches:.,rpi5' \
    --patches 'Trusted Firmware-A@rpi4=tfa/patches:.' \
    out/tftp/build-info/rpi-uboot/build.json
```

`COMPONENT[@MODEL]=ROOT:SUB[,SUB...]`: `ROOT` is a patches directory, each `SUB` a directory below it (`.` for `ROOT` itself). A patch is named by its path below `ROOT`. With `@MODEL` the component whose `for` lists the model is taken. A component whose patches come from two directories is given once per directory, and the two lists are joined: Trusted Firmware-A of the Pi 5 under UEFI takes `tfa/patches` and `rpi-uefi-build/patches/rpi5-tfa`:

```sh
    --patches 'Trusted Firmware-A@rpi5=tfa/patches:.' \
    --patches 'Trusted Firmware-A@rpi5=rpi-uefi-build/patches:rpi5-tfa'
```

## Tests

```sh
sh build-info/test.sh
```

The good records it checks are [ui-build/testdata/records/](../ui-build/testdata/records/), the fixtures of the ui's own tests: what the checker accepts and what the ui reads are the same files.
