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
FROM ${IMAGE_DEBIAN_TRIXIE}

# nfs-ganesha + its VFS back end (exports a local directory); rpcbind for
# NFSv3; netbase for /etc/services (without it the RPC library cannot find
# rpcbind and NFSv3 is not registered); dbus for ganesha's admin interface;
# openssh-client for nfs-root (new SSH host keys for a copied root); jq for
# the image's records (build-info/nfs/, README "Records").
# Ganesha from trixie-backports, not trixie's 6.5: 6.5 answers the NFSv4.1
# operation GET_DIR_DELEGATION with OP_ILLEGAL, which Linux 6.19 and newer
# (they ask for directory delegations by default) turn into "Remote I/O
# error" on every directory lookup; Ubuntu 26.04 could not boot from an
# NFSv4 root. Fixed upstream in V7.0 (commit 98eb77c).
RUN echo 'deb http://deb.debian.org/debian trixie-backports main' \
      > /etc/apt/sources.list.d/backports.list \
 && apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      -t trixie-backports nfs-ganesha nfs-ganesha-vfs \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      rpcbind netbase dbus openssh-client jq \
 && rm -rf /var/lib/apt/lists/* \
 && dpkg-query -W -f='${Package} ${Version}\n' nfs-ganesha > /nfs-ganesha.version

# What the image was built from (/build-info/build.json; start.sh copies it
# to the data directory). The three arguments come from the CI workflow.
ARG BUILT_BY_REPOSITORY=unknown
ARG BUILT_BY_COMMIT=unknown
ARG BUILT_BY_RUN="by hand"
COPY --from=build-info record.sh /record.sh
RUN . /record.sh \
 && record_begin nfs \
 && record_component "NFS-Ganesha" source=https://github.com/nfs-ganesha/nfs-ganesha \
      version="$(dpkg-query -W -f='${Version}' nfs-ganesha)" \
 && record_write_build /build-info

COPY start.sh /start.sh
COPY nfs-root /usr/local/bin/nfs-root
RUN chmod 755 /usr/local/bin/nfs-root

ENTRYPOINT ["/bin/sh", "/start.sh"]
