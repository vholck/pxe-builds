#!/bin/sh
# Tests of record.sh and check.sh. Run from anywhere; needs jq.
#   sh build-info/test.sh
# The good records are the fixtures of the ui's tests, so that what the
# checker accepts and what the ui reads are the same files.

set -u
command -v jq >/dev/null 2>&1 || { echo "build-info/test.sh: jq is not installed" >&2; exit 2; }
here=$(cd "$(dirname "$0")" && pwd)
good="$here/../ui-build/testdata/records"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failed=0

fail() {
    echo "FAIL: $*" >&2
    failed=$((failed + 1))
}

# 1. every fixture fits
# shellcheck disable=SC2046  # one argument per file
sh "$here/check.sh" $(find "$good" -name '*.json' | sort) >"$tmp/out" 2>&1 || { cat "$tmp/out" >&2; fail "a fixture record does not fit"; }

# 2. each fault is found, and named
# bad FILE FILTER WORDS: FILTER (jq) spoils the good FILE; the checker must
# refuse it with a message that contains WORDS.
bad() {
    mkdir -p "$tmp/bad"
    out="$tmp/bad/${1##*/}"
    jq "$2" "$good/$1" >"$out" || { fail "filter $2"; return; }
    if sh "$here/check.sh" "$out" >"$tmp/out" 2>&1; then
        fail "accepted after: $2"
    elif ! grep -q -- "$3" "$tmp/out"; then
        fail "after: $2: no message with '$3':"
        cat "$tmp/out" >&2
    fi
}
b=rpi-uboot/build.json
s=smb/settings.json
bad $b '.format = 2' 'format: is not 1'
bad $b '.image = ""' 'image: missing'
bad $b 'del(.built_by)' 'built_by: missing'
bad $b '.built_by.commit = "13beb20"' 'built_by: "commit"'
bad $b 'del(.built_by.run)' 'by hand'
bad $b 'del(.components)' 'components: not a list'
bad $b 'del(.components[0].patches)' 'U-Boot: no "patches" list'
bad $b 'del(.components[1].options)' 'U-Boot: no "options" list'
bad $b '.components[0].patches += [.components[0].patches[0]]' 'listed twice'
bad $b '.components[2].commit = "87cc230"' 'not a full commit id'
bad $b 'del(.components[3].commit)' 'neither "version" nor "commit"'
bad $b '.components[0].built = "yesterday"' '"built" is not a time'
bad $b '.components[0].for = []' '"for" is a list'
bad $b '.components[0].for = "rpi3"' '"for" is a list'
bad $b '.components[1].for = ["rpi4", "rpi5"]' 'U-Boot v2026.10 for rpi4 is listed 2 times'
bad $b '.components[2].options[0] = {"name": "X"}' 'no "value"'
# two versions of one source side by side are allowed
jq '.components[1].version = "v2026.07" | .components[1].for = ["rpi4", "rpi5"]' "$good/$b" >"$tmp/build.json"
sh "$here/check.sh" "$tmp/build.json" >"$tmp/out" 2>&1 || { cat "$tmp/out" >&2; fail "two versions of one component were refused"; }
bad $b '.components[0] = "U-Boot"' 'not an object'
bad $b 'del(.settings[0].default)' 'UBOOT_RPI4_ARMSTUB: no "default"'
bad $b '.settings = {}' 'settings: not a list'
bad $s '.settings[1].value = "hunter2"' 'a secret must not have'
bad $s '.settings[1].default = ""' 'a secret must not have'
bad $s 'del(.settings[1].set)' 'a secret needs "set"'
bad $s '.settings[0].secret = false' '"secret" is either true or left out'
bad $s '.settings[0].set = true' 'only for a secret'
bad $s '.settings[0].value = 5' 'SMB_USER: no "value"'
bad $s '.settings += [.settings[0]]' 'SMB_USER is listed 2 times'
bad $s 'del(.started)' 'started: is not a time'
bad $s '.started = "2026-12-05 21:02"' 'started: is not a time'
bad $s 'del(.settings)' 'settings: not a list'
bad $s '.components = []' 'no "components"'
bad $s '[.]' 'not a JSON object'

printf '{ "format": 1,' >"$tmp/build.json"
sh "$here/check.sh" "$tmp/build.json" >"$tmp/out" 2>&1 && fail "accepted half a file"
grep -q 'not valid JSON' "$tmp/out" || fail "half a file: no 'not valid JSON'"
sh "$here/check.sh" "$tmp/none.json" >"$tmp/out" 2>&1 && fail "accepted a missing file"

# 3. the patch files on disk
mkdir -p "$tmp/patches/rpi5" "$tmp/tfa"
: >"$tmp/patches/0001-first-example.patch"
: >"$tmp/patches/0002-second-example.patch"
: >"$tmp/patches/README.md"
: >"$tmp/patches/rpi5/0001-pi5-example.patch"
: >"$tmp/tfa/0001-tfa-example.patch"
sh "$here/check.sh" --patches "U-Boot@rpi3=$tmp/patches:." --patches "U-Boot@rpi5=$tmp/patches:.,rpi5" \
    --patches "Trusted Firmware-A=$tmp/tfa:." "$good/$b" >"$tmp/out" 2>&1 || { cat "$tmp/out" >&2; fail "--patches: equal lists refused"; }
: >"$tmp/patches/rpi5/0002-new.patch"
sh "$here/check.sh" --patches "U-Boot@rpi5=$tmp/patches:.,rpi5" "$good/$b" >"$tmp/out" 2>&1 && fail "--patches: a patch file missing from the record was accepted"
grep -q 'U-Boot for rpi5 does not list rpi5/0002-new.patch' "$tmp/out" || { cat "$tmp/out" >&2; fail "--patches: message for a missing patch"; }
rm "$tmp/patches/0002-second-example.patch" "$tmp/patches/rpi5/0002-new.patch"
sh "$here/check.sh" --patches "U-Boot@rpi4=$tmp/patches:." "$good/$b" >"$tmp/out" 2>&1 && fail "--patches: a recorded patch without a file was accepted"
grep -q 'U-Boot for rpi4 lists 0002-second-example.patch' "$tmp/out" || { cat "$tmp/out" >&2; fail "--patches: message for a patch without a file"; }
sh "$here/check.sh" --patches "EDK2=$tmp/tfa:." "$good/$b" >"$tmp/out" 2>&1 && fail "--patches: an unknown component was accepted"
grep -q 'no component EDK2' "$tmp/out" || fail "--patches: message for an unknown component"
sh "$here/check.sh" --patches "U-Boot=$tmp/nowhere:." "$good/$b" >"$tmp/out" 2>&1
[ $? -eq 2 ] || fail "--patches: a missing directory is wrong use (exit 2)"
# one component with patches from two roots: given once per root, the lists are joined
mkdir -p "$tmp/image/rpi4-tfa"
: >"$tmp/image/rpi4-tfa/0001-model-example.patch"
jq '.components[2].patches += ["rpi4-tfa/0001-model-example.patch"]' "$good/$b" >"$tmp/two-roots.json"
sh "$here/check.sh" --patches "Trusted Firmware-A@rpi4=$tmp/tfa:." --patches "Trusted Firmware-A@rpi4=$tmp/image:rpi4-tfa" \
    "$tmp/two-roots.json" >"$tmp/out" 2>&1 || { cat "$tmp/out" >&2; fail "--patches: two roots of one component refused"; }
sh "$here/check.sh" --patches "Trusted Firmware-A@rpi4=$tmp/tfa:." "$tmp/two-roots.json" >"$tmp/out" 2>&1 \
    && fail "--patches: a patch of a root that was not given was accepted"
grep -q 'lists rpi4-tfa/0001-model-example.patch' "$tmp/out" || { cat "$tmp/out" >&2; fail "--patches: message for a patch of another root"; }
sh "$here/check.sh" --patches "Trusted Firmware-A@rpi4=$tmp/tfa:." --patches "Trusted Firmware-A@rpi4=$tmp/image:rpi4-tfa" \
    "$good/$b" >"$tmp/out" 2>&1 && fail "--patches: a patch of the second root missing from the record was accepted"

# 4. what record.sh writes fits, and says what it was given
# shellcheck source=build-info/record.sh
. "$here/record.sh"
secret='s3cret "value" with $pecial\chars'
(
    set -e
    BUILT_BY_REPOSITORY=https://github.com/example/pxe-builds
    BUILT_BY_COMMIT=1111111111111111111111111111111111111111
    BUILT_BY_RUN=https://github.com/example/pxe-builds/actions/runs/1
    record_begin example
    record_component "U-Boot" for="rpi3  rpi4" source=https://github.com/u-boot/u-boot version=v2026.10 \
        commit=2222222222222222222222222222222222222222 built="$(record_now)"
    record_patch 0001-first-example.patch '0002-with "quotes" and \backslash.patch'
    record_option CONFIG_EXAMPLE_OPTION y
    record_component "Device trees" version=v7.3-dts commit= source=
    record_component "Some package" version="1.2-3"
    record_option WITH_SPACES 'a b  c'
    record_setting CONSOLE_MAIN hdmi serial
    record_setting CLIENTS "" "" "the LAN subnet 192.0.2.0/24"
    record_secret PASSWORD "$secret"
    record_secret OTHER_PASSWORD ""
    record_write_build "$tmp/rec/build-info/example"
    record_write_settings "$tmp/rec/build-info/example"
) || fail "record.sh: a function failed"
sh "$here/check.sh" "$tmp/rec/build-info/example/build.json" "$tmp/rec/build-info/example/settings.json" >"$tmp/out" 2>&1 \
    || { cat "$tmp/out" >&2; fail "record.sh: its records do not fit"; }
want() {
    got=$(jq -c "$2" "$tmp/rec/build-info/example/$1" 2>&1)
    [ "$got" = "$3" ] || fail "record.sh: $1 $2 is $got, expected $3"
}
want build.json '.image' '"example"'
want build.json '.built_by.run' '"https://github.com/example/pxe-builds/actions/runs/1"'
want build.json '.components | length' '3'
want build.json '.components[0].for' '["rpi3","rpi4"]'
want build.json '.components[0].patches' '["0001-first-example.patch","0002-with \"quotes\" and \\backslash.patch"]'
want build.json '.components[0].options' '[{"name":"CONFIG_EXAMPLE_OPTION","value":"y"}]'
want build.json '.components[1] | keys' '["name","options","patches","version"]'
want build.json '.components[2].options[0].value' '"a b  c"'
want build.json '.settings | length' '4'
want settings.json '.settings[0]' '{"name":"CONSOLE_MAIN","value":"hdmi","default":"serial"}'
want settings.json '.settings[1].effect' '"the LAN subnet 192.0.2.0/24"'
want settings.json '.settings[2]' '{"name":"PASSWORD","secret":true,"set":true}'
want settings.json '.settings[3]' '{"name":"OTHER_PASSWORD","secret":true,"set":false}'
grep -r -q 's3cret' "$tmp/rec" && fail "record.sh: the secret's value is in a record"
[ -z "$(find "$tmp/rec" -name '.*.tmp')" ] || fail "record.sh: a temporary file was left"

# a build by hand, and wrong use
(
    set -e
    unset BUILT_BY_REPOSITORY BUILT_BY_COMMIT BUILT_BY_RUN
    record_begin byhand
    record_write_build "$tmp/hand"
) || fail "record.sh: a record without components failed"
want_hand=$(jq -c '.built_by' "$tmp/hand/build.json")
[ "$want_hand" = '{"repository":"unknown","commit":"unknown","run":"by hand"}' ] || fail "record.sh: built_by of a build by hand is $want_hand"
sh "$here/check.sh" "$tmp/hand/build.json" >"$tmp/out" 2>&1 || { cat "$tmp/out" >&2; fail "record.sh: the record of a build by hand does not fit"; }
(RECORD_IMAGE=''; record_setting A b c) 2>/dev/null && fail "record.sh: record_setting before record_begin succeeded"
(record_begin x && record_patch a.patch) 2>/dev/null && fail "record.sh: record_patch without a component succeeded"
(record_begin x && record_component N colour=blue) 2>/dev/null && fail "record.sh: an unknown argument was accepted"

# a service copies the build.json it carries to its data directory at start
(
    set -e
    record_begin byhand
    record_install_build "$tmp/hand/build.json" "$tmp/data/build-info/byhand"
    record_setting ENABLED 1 0 "the server runs"
    record_write_settings "$tmp/data/build-info/byhand"
) || fail "record.sh: record_install_build failed"
cmp -s "$tmp/hand/build.json" "$tmp/data/build-info/byhand/build.json" || fail "record.sh: the installed build.json differs from the one built"
[ "$(stat -c %a "$tmp/data/build-info/byhand/settings.json" 2>/dev/null)" = 644 ] || fail "record.sh: settings.json is not mode 644"
(record_begin x && record_install_build "$tmp/none.json" "$tmp/data/x") 2>/dev/null && fail "record.sh: record_install_build of a missing file succeeded"
[ ! -e "$tmp/data/x/build.json" ] || fail "record.sh: record_install_build of a missing file wrote one"
if [ "$(id -u)" = 0 ]; then
    (
        set -e
        RECORD_OWNER=1234:1234
        record_begin owned
        record_write_settings "$tmp/owned/build-info/owned"
    ) || fail "record.sh: RECORD_OWNER: writing failed"
    for f in "$tmp/owned/build-info" "$tmp/owned/build-info/owned" "$tmp/owned/build-info/owned/settings.json"; do
        [ "$(stat -c %u:%g "$f")" = 1234:1234 ] || fail "record.sh: RECORD_OWNER: $f belongs to $(stat -c %u:%g "$f")"
    done
fi

# a build in parts: each model saves its components, the end joins them
fw=3333333333333333333333333333333333333333
part() {    # part MODEL BUILT EXTRA...: the components of one model
    record_begin parts
    record_component "U-Boot" for="$1" version=v2026.10 commit=2222222222222222222222222222222222222222 built="$2"
    record_patch 0001-first-example.patch
    [ "$1" != rpi5 ] || record_patch rpi5/0001-pi5-example.patch
    record_component "Raspberry Pi firmware" for="$1" source=https://github.com/raspberrypi/firmware commit=$fw
    record_component "Device trees" for="$1" version=v7.3-dts
    [ "$1" != rpi5 ] || record_option rp1-uart0.dtsi included
    record_component "Build tool" version=1.0
    record_save_components "$tmp/parts/generic-$1/record-components.json"
}
(
    set -e
    part rpi3 2026-12-03T08:00:00Z
    part rpi4 2026-12-03T08:01:00Z
    part rpi5 2026-12-03T08:02:00Z
    record_begin parts
    record_component "Trusted Firmware-A" for=rpi4 version=v2.16.0
    record_save_components "$tmp/parts/generic-rpi4/record-tfa.json"
    record_begin parts
    for m in rpi3 rpi4 rpi5; do
        record_join_components "$tmp/parts/generic-$m/record-components.json"
        [ ! -f "$tmp/parts/generic-$m/record-tfa.json" ] || record_join_components "$tmp/parts/generic-$m/record-tfa.json"
    done
    record_join_components "$tmp/parts/generic-rpi4/record-components.json"     # twice: changes nothing
    record_write_build "$tmp/parts/out"
) || fail "record.sh: saving or joining components failed"
sh "$here/check.sh" --patches "U-Boot@rpi3=$tmp/patches:." --patches "U-Boot@rpi5=$tmp/patches:.,rpi5" "$tmp/parts/out/build.json" >"$tmp/out" 2>&1 \
    || { cat "$tmp/out" >&2; fail "record.sh: the joined record does not fit"; }
joined() {
    got=$(jq -c "$1" "$tmp/parts/out/build.json" 2>&1)
    [ "$got" = "$2" ] || fail "record.sh: joined $1 is $got, expected $2"
}
joined '[.components[] | .name + " " + ((.for // []) | join(","))]' \
    '["U-Boot rpi3","Raspberry Pi firmware rpi3,rpi4,rpi5","Device trees rpi3,rpi4","Build tool ","U-Boot rpi4","Trusted Firmware-A rpi4","U-Boot rpi5","Device trees rpi5"]'
joined '[.components[] | select(.name == "U-Boot") | .built]' '["2026-12-03T08:00:00Z","2026-12-03T08:01:00Z","2026-12-03T08:02:00Z"]'
joined '.components[6].patches' '["0001-first-example.patch","rpi5/0001-pi5-example.patch"]'
(record_begin x && record_join_components "$tmp/none.json") 2>/dev/null && fail "record.sh: joining a missing file succeeded"
printf '{"name": "U-Boot"}\n' >"$tmp/not-a-list.json"
(record_begin x && record_join_components "$tmp/not-a-list.json") 2>/dev/null && fail "record.sh: joining a file that is not a list succeeded"
(RECORD_IMAGE=''; record_save_components "$tmp/x.json") 2>/dev/null && fail "record.sh: record_save_components before record_begin succeeded"

if [ "$failed" -gt 0 ]; then
    echo "build-info/test.sh: $failed failed" >&2
    exit 1
fi
echo "build-info/test.sh: all passed"
