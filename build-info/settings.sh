#!/bin/sh
# Build settings: build.env at the top of the repository is the only file that
# gives them a value. No script, Dockerfile, compose file or workflow carries
# a default of its own (.github/scripts/check-settings.py checks it). Source
# this file; it runs nothing by itself. Plain sh (works in busybox and dash).
#
# In a build script, or in a Dockerfile RUN step that uses ARGs:
#
#   . /settings.sh
#   require_settings CONSOLE_MAIN RPI5_FAN ...
#
# stops with one message naming every setting that is not set. An empty value
# is set: UBOOT_PRE_DHCP_SLEEP= is valid, a missing UBOOT_PRE_DHCP_SLEEP is not.
# A build script lists every build.env setting it reads in one
# require_settings call at the start of a line; CI passes exactly those.
#
# In CI and for a build by hand, from the top of the repository, after
#   set -a; . ./build.env; set +a
# these print the names of settings, one per line, to pass by name: docker
# takes the value of "--build-arg NAME" and "-e NAME" from the environment.
#
#   settings_keys [FILE]            every setting FILE (default build.env) sets
#   settings_args DOCKERFILE        the settings DOCKERFILE takes as ARG
#   settings_required SCRIPT        the settings SCRIPT names in require_settings
#
#   docker build $(settings_args ipxe-build/Dockerfile | sed 's/^/--build-arg /') ...
#   docker run $(settings_required rpi-uboot-build/build.sh | sed 's/^/-e /') ...
#
# build.env holds plain NAME=value lines: a value with a space is quoted, and
# nothing in it is expanded, so sh, docker compose and the checks read it alike.

# require_settings NAME...: every NAME must be set (empty counts as set).
require_settings() {
    _rs_missing=
    for _rs_name in "$@"; do
        case "$_rs_name" in
            ''|[0-9]*|*[!A-Za-z0-9_]*) echo "require_settings: '$_rs_name' is not a variable name" >&2; exit 1 ;;
        esac
        _rs_set=
        eval "_rs_set=\${$_rs_name+set}"
        [ "$_rs_set" = set ] || _rs_missing="$_rs_missing $_rs_name"
    done
    [ -n "$_rs_missing" ] || return 0
    echo "ERROR: build setting(s) not set:$_rs_missing" >&2
    echo "Their values are in build.env at the top of the repository, the only place that sets them; pass them from there (README.md of the repository, \"Building\")." >&2
    exit 1
}

# settings_keys [FILE]: the names FILE assigns (NAME=... at the start of a line).
settings_keys() {
    sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p' "${1:-build.env}"
}

# settings_args DOCKERFILE [FILE]: the ARGs of DOCKERFILE that are settings of
# FILE (default build.env), in the Dockerfile's order, each once. The match is
# a case pattern, not "... | grep -q": under pipefail that drops a name when
# grep leaves at the match before the list is written (SIGPIPE).
settings_args() {
    _sa_nl='
'
    _sa_keys=$_sa_nl$(settings_keys "${2:-build.env}")$_sa_nl
    sed -n 's/^[[:space:]]*ARG[[:space:]]\{1,\}\([A-Za-z_][A-Za-z0-9_]*\).*/\1/p' "$1" | awk '!seen[$0]++' |
        while IFS= read -r _sa_name; do
            case "$_sa_keys" in *"$_sa_nl$_sa_name$_sa_nl"*) echo "$_sa_name" ;; esac
        done
}

# settings_required SCRIPT: the names of the require_settings call that starts
# a line of SCRIPT (continued over lines ending in a backslash).
settings_required() {
    awk '
        /^require_settings[[:space:]]/ { on = 1; sub(/^require_settings[[:space:]]+/, "") }
        on { cont = sub(/\\[[:space:]]*$/, ""); n = split($0, w, /[[:space:]]+/)
             for (i = 1; i <= n; i++) if (w[i] != "") print w[i]
             if (!cont) on = 0 }
    ' "$1"
}
