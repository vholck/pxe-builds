# check=skip=InvalidDefaultArgInFrom
# NFS server (NFS_ENABLED=1) for root file systems of diskless machines.
# User-space nfs-ganesha, so the host needs no kernel NFS server or module.
# Built by .github/workflows/build-nfs.yml; by hand:
#   set -a; . ./build.env; set +a; . build-info/settings.sh
#   docker build $(settings_args nfs-build/Dockerfile | sed 's/^/--build-arg /') \
#     --build-context build-info=build-info -t local/pxe-nfs nfs-build
# Base image: name:tag@digest from build.env, without a default (build.env
# is its only source; hence the check skipped in the first line)
ARG IMAGE_DEBIAN_TRIXIE

# Stage 1: Debian's nfs-ganesha 9.14 from trixie-backports, built again with
# patches/. Unpatched it lets a CLOSE and an OPEN of the same file cross, and
# a Linux client then waits 5 s in open(): a program on an NFSv4.1+ root hangs
# when it is started just as another copy of it ends. No Debian package that
# installs on trixie has the fix (UPSTREAM-TRACKING.md, "NFS-Ganesha").
FROM ${IMAGE_DEBIAN_TRIXIE} AS ganesha
RUN echo 'deb http://deb.debian.org/debian trixie-backports main' \
      > /etc/apt/sources.list.d/backports.list \
 && apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      dpkg-dev fakeroot patch
# The pin, without defaults: build.env has the values
ARG GANESHA_DEBIAN_VERSION
ARG GANESHA_DSC_SHA256
COPY --from=build-info settings.sh /settings.sh
COPY build-ganesha.sh /build-ganesha.sh
COPY patches/ /patches/
RUN sh /build-ganesha.sh

# Stage 2: the image
FROM ${IMAGE_DEBIAN_TRIXIE}

# nfs-ganesha + its VFS back end (exports a local directory) from stage 1, what
# they depend on from Debian; rpcbind for NFSv3; netbase for /etc/services
# (without it the RPC library cannot find rpcbind and NFSv3 is not registered);
# dbus for ganesha's admin interface; openssh-client for nfs-root (new SSH host
# keys for a copied root); jq for the image's records (build-info/nfs/, README
# "Records").
# Ganesha of trixie-backports, not trixie's 6.5: 6.5 answers the NFSv4.1
# operation GET_DIR_DELEGATION with OP_ILLEGAL, which Linux 6.19 and newer
# (they ask for directory delegations by default) turn into "Remote I/O
# error" on every directory lookup; Ubuntu 26.04 could not boot from an
# NFSv4 root. Fixed upstream in V7.0 (commit 98eb77c).
# The version file names the patches too, and the build fails when anything but
# the patched package was installed.
RUN --mount=type=bind,from=ganesha,source=/out,target=/ganesha \
    echo 'deb http://deb.debian.org/debian trixie-backports main' \
      > /etc/apt/sources.list.d/backports.list \
 && apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      -t trixie-backports /ganesha/nfs-ganesha.deb /ganesha/nfs-ganesha-vfs.deb \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      rpcbind netbase dbus openssh-client jq \
 && rm -rf /var/lib/apt/lists/* \
 && for package in nfs-ganesha nfs-ganesha-vfs; do \
      [ "$(dpkg-query -W -f='${Version}' "$package")" = "$(cat /ganesha/version)" ] || exit 1; \
    done \
 && echo "nfs-ganesha $(cat /ganesha/version), patches:$(sed 's/^/ /; s/[.]patch$//' /ganesha/patches | tr -d '\n')" \
      > /nfs-ganesha.version

# What the image was built from (/build-info/build.json; start.sh copies it
# to the data directory). The three arguments come from the CI workflow.
ARG BUILT_BY_REPOSITORY=unknown
ARG BUILT_BY_COMMIT=unknown
ARG BUILT_BY_RUN="by hand"
COPY --from=build-info record.sh /record.sh
RUN --mount=type=bind,from=ganesha,source=/out,target=/ganesha \
    . /record.sh \
 && record_begin nfs \
 && record_component "NFS-Ganesha" source=https://github.com/nfs-ganesha/nfs-ganesha \
      version="$(cat /ganesha/version)" \
 && while IFS= read -r patch; do record_patch "$patch" || exit 1; done < /ganesha/patches \
 && record_write_build /build-info

COPY start.sh /start.sh
COPY nfs-root /usr/local/bin/nfs-root
RUN chmod 755 /usr/local/bin/nfs-root

ENTRYPOINT ["/bin/sh", "/start.sh"]
