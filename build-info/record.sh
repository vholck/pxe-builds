#!/bin/sh
# Functions that write an image's records, build-info/<image>/build.json and
# build-info/<image>/settings.json (format: README.md of the repository,
# "Build and settings records"). Source this file; it runs nothing by itself.
# Plain sh (works in busybox), needs jq.
#
#   . /record.sh
#   record_begin rpi-uboot
#   record_component "U-Boot" for="rpi3 rpi4" source=https://github.com/u-boot/u-boot \
#       version=v2026.10 commit="$(git -C u-boot rev-parse HEAD)" built="$(record_now)"
#   record_patch 0001-example.patch         # in the loop that applies the patches
#   record_option CONFIG_EXAMPLE y
#   record_setting CONSOLE_MAIN "$CONSOLE_MAIN" serial
#   record_write_build /out/build-info/rpi-uboot
#
# and in the script that runs when the container starts:
#
#   record_begin rpi-uefi
#   record_setting RPI4_UEFI_SERIALS "$RPI4_UEFI_SERIALS" "" "1 Pi 4 boots UEFI"
#   record_secret SMB_PASSWORD "${SMB_PASSWORD:-}"
#   record_write_settings /tftp/build-info/rpi-uefi
#
# Every function returns non-zero when it fails (jq missing, no record_begin),
# so a script under "set -e" stops instead of writing half a record.
#
# record_write_build takes "built_by" from the environment:
#   BUILT_BY_REPOSITORY  URL of the repository that was built (default "unknown")
#   BUILT_BY_COMMIT      its commit (default "unknown")
#   BUILT_BY_RUN         URL of the CI run (default "by hand")
#
# An image that is a service writes build.json into itself at build time and
# copies it to its data directory at start:
#
#   record_install_build /build-info/build.json /srv/data/build-info/nfs
#
# RECORD_OWNER (uid:gid), when set, becomes the owner of the files written
# and of a directory that had to be made.

RECORD_FORMAT=1
RECORD_IMAGE=
RECORD_COMPONENTS='[]'
RECORD_SETTINGS='[]'

# record_now: the time now, in the form the records use.
record_now() {
    date -u +%Y-%m-%dT%H:%M:%SZ
}

# record_begin IMAGE: start the records of an image; forgets what was added before.
record_begin() {
    [ -n "${1:-}" ] || { echo "record_begin: no image name" >&2; return 1; }
    command -v jq >/dev/null 2>&1 || { echo "record_begin: jq is not installed" >&2; return 1; }
    RECORD_IMAGE=$1
    RECORD_COMPONENTS='[]'
    RECORD_SETTINGS='[]'
}

_record_begun() {
    [ -n "$RECORD_IMAGE" ] || { echo "$1: call record_begin first" >&2; return 1; }
}

# record_component NAME [for="MODEL ..."] [source=URL] [version=V] [commit=C] [built=TIME]
# Adds a component with no patches and no options. An empty value leaves the
# field out. record_patch and record_option add to the component added last.
record_component() {
    _record_begun record_component || return 1
    [ -n "${1:-}" ] || { echo "record_component: no name" >&2; return 1; }
    _rc_name=$1
    shift
    _rc_for='' _rc_source='' _rc_version='' _rc_commit='' _rc_built=''
    for _rc_arg in "$@"; do
        case "$_rc_arg" in
            for=*) _rc_for=${_rc_arg#for=} ;;
            source=*) _rc_source=${_rc_arg#source=} ;;
            version=*) _rc_version=${_rc_arg#version=} ;;
            commit=*) _rc_commit=${_rc_arg#commit=} ;;
            built=*) _rc_built=${_rc_arg#built=} ;;
            *) echo "record_component: unknown argument '$_rc_arg'" >&2; return 1 ;;
        esac
    done
    _rc_new=$(jq -c -n --argjson all "$RECORD_COMPONENTS" --arg name "$_rc_name" --arg for "$_rc_for" \
        --arg source "$_rc_source" --arg version "$_rc_version" --arg commit "$_rc_commit" --arg built "$_rc_built" '
        def field($k; $v): if $v == "" then {} else {($k): $v} end;
        $all + [ {name: $name}
          + (($for | split(" ") | map(select(. != ""))) as $f | if ($f | length) > 0 then {for: $f} else {} end)
          + field("source"; $source) + field("version"; $version) + field("commit"; $commit) + field("built"; $built)
          + {patches: [], options: []} ]') || return 1
    RECORD_COMPONENTS=$_rc_new
}

_record_has_component() {
    [ "$RECORD_COMPONENTS" != '[]' ] || { echo "$1: call record_component first" >&2; return 1; }
}

# record_patch FILE...: patches applied to the component added last, in this order.
record_patch() {
    _record_begun record_patch || return 1
    _record_has_component record_patch || return 1
    for _rp_file in "$@"; do
        _rp_new=$(jq -c -n --argjson all "$RECORD_COMPONENTS" --arg p "$_rp_file" \
            '$all | .[-1].patches += [$p]') || return 1
        RECORD_COMPONENTS=$_rp_new
    done
}

# record_option NAME VALUE: a build option of the component added last that
# differs from the upstream default.
record_option() {
    _record_begun record_option || return 1
    _record_has_component record_option || return 1
    [ -n "${1:-}" ] || { echo "record_option: no name" >&2; return 1; }
    _ro_new=$(jq -c -n --argjson all "$RECORD_COMPONENTS" --arg n "$1" --arg v "${2:-}" \
        '$all | .[-1].options += [{name: $n, value: $v}]') || return 1
    RECORD_COMPONENTS=$_ro_new
}

# record_setting NAME VALUE DEFAULT [EFFECT]: a setting with the image's own
# default beside it. EFFECT: one short sentence, where the value alone does
# not say what happens.
record_setting() {
    _record_begun record_setting || return 1
    [ -n "${1:-}" ] || { echo "record_setting: no name" >&2; return 1; }
    _rs_new=$(jq -c -n --argjson all "$RECORD_SETTINGS" --arg n "$1" --arg v "${2:-}" --arg d "${3:-}" --arg e "${4:-}" \
        '$all + [{name: $n, value: $v, default: $d} + (if $e == "" then {} else {effect: $e} end)]') || return 1
    RECORD_SETTINGS=$_rs_new
}

# record_secret NAME VALUE: records only whether VALUE is empty or not. The
# value itself is not passed to any program and is not written anywhere.
record_secret() {
    _record_begun record_secret || return 1
    [ -n "${1:-}" ] || { echo "record_secret: no name" >&2; return 1; }
    _rx_set=false
    [ -z "${2:-}" ] || _rx_set=true
    _rx_new=$(jq -c -n --argjson all "$RECORD_SETTINGS" --arg n "$1" --argjson s "$_rx_set" \
        '$all + [{name: $n, secret: true, set: $s}]') || return 1
    RECORD_SETTINGS=$_rx_new
}

# _record_put DIR FILE: stdin becomes DIR/FILE in one step, so that a reader
# never sees half a file.
_record_put() {
    if [ ! -d "$1" ]; then
        mkdir -p "$1" || return 1
        [ -z "${RECORD_OWNER:-}" ] || chown "$RECORD_OWNER" "$1" "${1%/*}" 2>/dev/null || true
    fi
    cat > "$1/.$2.tmp" || return 1
    [ -s "$1/.$2.tmp" ] || { rm -f "$1/.$2.tmp"; echo "record: nothing to write to $1/$2" >&2; return 1; }
    chmod 644 "$1/.$2.tmp" || true
    [ -z "${RECORD_OWNER:-}" ] || chown "$RECORD_OWNER" "$1/.$2.tmp" 2>/dev/null || true
    mv -f "$1/.$2.tmp" "$1/$2"
}

# record_install_build FILE DIR: copies a build.json written at build time
# (FILE, inside the image) to DIR/build.json.
record_install_build() {
    [ -n "${1:-}" ] && [ -n "${2:-}" ] || { echo "record_install_build: needs FILE and DIR" >&2; return 1; }
    [ -s "$1" ] || { echo "record_install_build: no file $1" >&2; return 1; }
    _record_put "$2" build.json < "$1"
}

# record_write_build DIR: writes DIR/build.json (components, and the settings
# when there are any).
record_write_build() {
    _record_begun record_write_build || return 1
    [ -n "${1:-}" ] || { echo "record_write_build: no directory" >&2; return 1; }
    jq -n --argjson format "$RECORD_FORMAT" --arg image "$RECORD_IMAGE" \
        --arg repository "${BUILT_BY_REPOSITORY:-unknown}" --arg commit "${BUILT_BY_COMMIT:-unknown}" \
        --arg run "${BUILT_BY_RUN:-by hand}" \
        --argjson components "$RECORD_COMPONENTS" --argjson settings "$RECORD_SETTINGS" '
        {format: $format, image: $image,
         built_by: {repository: $repository, commit: $commit, run: $run},
         components: $components}
        + (if ($settings | length) > 0 then {settings: $settings} else {} end)' \
        | _record_put "$1" build.json
}

# record_write_settings DIR: writes DIR/settings.json with the time now as "started".
record_write_settings() {
    _record_begun record_write_settings || return 1
    [ -n "${1:-}" ] || { echo "record_write_settings: no directory" >&2; return 1; }
    jq -n --argjson format "$RECORD_FORMAT" --arg image "$RECORD_IMAGE" --arg started "$(record_now)" \
        --argjson settings "$RECORD_SETTINGS" \
        '{format: $format, image: $image, started: $started, settings: $settings}' \
        | _record_put "$1" settings.json
}
