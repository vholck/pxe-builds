#!/usr/bin/env bash
# Prints the SOURCE_DATE_EPOCH of a firmware build: the commit time of the
# commit that is checked out, in seconds since 1970. The one place that says
# which time that is; build-rpi-uboot.yml and build-rpi-uefi.yml pass it to
# their builds, so that two builds of one commit give the same binaries
# (README.md, "Building"). For the same time in a build by hand, from the repository:
#
#   export SOURCE_DATE_EPOCH="$(bash .github/scripts/source-date-epoch.sh)"
#
# Not in build.env (it is not a setting, it changes with every commit) and not
# part of the inputs-<fingerprint> tag (a commit that changes none of an
# image's inputs must not build it again).
set -euo pipefail

git log -1 --format=%ct
