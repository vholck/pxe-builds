# check=skip=InvalidDefaultArgInFrom
# SMB file server (SMB_ENABLED=1) for installation media: a read-only share
# from which Windows Setup, started over the network in Windows PE, reads
# its files (the contents of a Windows ISO).
# Built by .github/workflows/build-smb.yml; by hand:
#   set -a; . ./build.env; set +a; . build-info/settings.sh
#   docker build $(settings_args smb-build/Dockerfile | sed 's/^/--build-arg /') \
#     --build-context build-info=build-info -t local/pxe-smb smb-build
# Base image: name:tag@digest from build.env, without a default (build.env
# is its only source; hence the check skipped in the first line)
ARG IMAGE_DEBIAN_TRIXIE
FROM ${IMAGE_DEBIAN_TRIXIE}

# samba: smbd only (no nmbd, no winbind, no AD DC); smbpasswd comes with
# samba-common-bin, a dependency. --no-install-recommends keeps out the
# printing and AD extras. jq for the image's records (build-info/smb/,
# README "Records").
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      samba jq \
 && rm -rf /var/lib/apt/lists/* /etc/samba/smb.conf \
 && dpkg-query -W -f='${Package} ${Version}\n' samba > /samba.version

# What the image was built from (/build-info/build.json; start.sh copies it
# to the data directory). The three arguments come from the CI workflow.
ARG BUILT_BY_REPOSITORY=unknown
ARG BUILT_BY_COMMIT=unknown
ARG BUILT_BY_RUN="by hand"
COPY --from=build-info record.sh /record.sh
RUN . /record.sh \
 && record_begin smb \
 && record_component "Samba" source=https://gitlab.com/samba-team/samba \
      version="$(dpkg-query -W -f='${Version}' samba)" \
 && record_write_build /build-info

COPY start.sh /start.sh

ENTRYPOINT ["/bin/sh", "/start.sh"]
