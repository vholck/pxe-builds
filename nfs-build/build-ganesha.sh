#!/bin/sh
# Builds Debian's NFS-Ganesha package again, from Debian's own source, with
# the patches of patches/ (why: UPSTREAM.md, "nfs-ganesha (nfs service)").
# Runs in the build stage of the Dockerfile, natively on every architecture;
# needs only Debian's archive. Result, for the image that is installed from it:
#   /out/nfs-ganesha.deb, /out/nfs-ganesha-vfs.deb   the packages
#   /out/version                                     their version
#   /out/patches                                     the patches applied, one per line
set -eu
. /settings.sh
require_settings GANESHA_DEBIAN_VERSION GANESHA_DSC_SHA256

suite=trixie-backports
# Added to Debian's version: higher than the package it is built from, lower
# than Debian's next one
suffix=+pxebuilds

# The pin first, before anything large is downloaded. Debian's archive keeps
# only the newest version of a suite, so a pinned version that is gone cannot
# be built, and a newer one may already have what the patches add.
echo "deb-src http://deb.debian.org/debian $suite main" > /etc/apt/sources.list.d/ganesha-source.list
apt-get update
offered=$(apt-cache showsrc --only-source nfs-ganesha | sed -n 's/^Version: //p' | sort -V | tail -n 1)
if [ "$offered" != "$GANESHA_DEBIAN_VERSION" ]; then
  {
    echo "ERROR: $suite now has nfs-ganesha ${offered:-(none)}, build.env pins $GANESHA_DEBIAN_VERSION."
    if [ -z "$offered" ]; then
      echo "The package is gone from there: look for it on https://tracker.debian.org/pkg/nfs-ganesha."
    elif dpkg --compare-versions "$offered" ge 9.15; then
      echo "This version has the CLOSE/OPEN fix of patches/0001 (in V9.15 and later): drop that patch."
      echo "Check the others before dropping them (UPSTREAM-TRACKING.md, \"Drop when\"):"
      echo "0002 (issue 1402) is needed as long as nfs4_state_id.c has 'status = NFS4ERR_STALE';"
      echo "0003 (CVE-2026-123042) is in V15.12, 0004 (CVE-2026-147502) in V16.0 and Debian's 15.13-4."
      echo "0005 (owner names) is in V9.16, 0006 (group names) in V15.10,"
      echo "0008 and 0009 (waiting for a lock) are in V15.10;"
      echo "0007 (deadlock) is needed with every version that has the CLOSE/OPEN fix, as long as"
      echo "nfs4_check_stateid_acquire_state_lock() takes the state lock before it reserves the lease."
      echo "With no patch left, install Debian's package again instead of building it."
    else
      echo "Read its changelog, then set GANESHA_DEBIAN_VERSION and GANESHA_DSC_SHA256 to it."
      echo "It is older than V9.15: the patches are still needed, except what Debian added itself."
    fi
  } >&2
  exit 1
fi

# apt checks the files against Debian's signed index; the checksum pins the
# .dsc, which has the checksums of the other source files.
mkdir -p /src /out
cd /src
apt-get source --download-only --only-source "nfs-ganesha=$GANESHA_DEBIAN_VERSION"
dsc=nfs-ganesha_$GANESHA_DEBIAN_VERSION.dsc
echo "$GANESHA_DSC_SHA256  $dsc" | sha256sum -c -
dpkg-source --extract "$dsc" ganesha
cd ganesha

# After Debian's own patches (dpkg-source has applied them). No fuzz: a patch
# that no longer fits fails the build.
: > /out/patches
for patch in /patches/*.patch; do
  echo "== ${patch##*/}"
  patch -p1 --fuzz=0 --forward < "$patch"
  echo "${patch##*/}" >> /out/patches
done

version=$GANESHA_DEBIAN_VERSION$suffix
{
  echo "nfs-ganesha ($version) $suite; urgency=medium"
  echo
  echo "  * Rebuilt for the nfs image of pxe-builds with these patches:"
  sed 's/^/    /' /out/patches
  echo
  echo " -- pxe-builds <pxe-builds@example.invalid>  $(date -R)"
  echo
  cat debian/changelog
} > /tmp/changelog
mv /tmp/changelog debian/changelog

# libntirpc from backports, as Debian builds it there; the rest from trixie
DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends -t "$suite" libntirpc-dev
DEBIAN_FRONTEND=noninteractive apt-get build-dep -y --no-install-recommends --arch-only ./

DEB_BUILD_OPTIONS="nocheck noautodbgsym parallel=$(nproc)"
export DEB_BUILD_OPTIONS
dpkg-buildpackage --build=any --no-sign > /tmp/build.log 2>&1 || {
  tail -n 100 /tmp/build.log >&2
  exit 1
}

arch=$(dpkg --print-architecture)
for package in nfs-ganesha nfs-ganesha-vfs; do
  cp "/src/${package}_${version}_$arch.deb" "/out/$package.deb"
done
echo "$version" > /out/version
