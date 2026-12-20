# check=skip=InvalidDefaultArgInFrom
# iSCSI target (ISCSI_ENABLED=1): one network disk per machine. User-space
# tgt, so the host needs no kernel iSCSI target (LIO) or module, and the
# container is not privileged.
# Built by .github/workflows/build-iscsi.yml; by hand:
#   set -a; . ./build.env; set +a; . build-info/settings.sh
#   docker build $(settings_args iscsi-build/Dockerfile | sed 's/^/--build-arg /') \
#     --build-context build-info=build-info -t local/pxe-iscsi iscsi-build
# Base image: name:tag@digest from build.env, without a default (build.env
# is its only source; hence the check skipped in the first line)
ARG IMAGE_DEBIAN_TRIXIE
FROM ${IMAGE_DEBIAN_TRIXIE}

# tgt: the iSCSI target (tgtd) and its admin tool (tgtadm); qemu-utils for
# qemu-img (empty disks; converting other image formats by hand); jq for the
# image's records (build-info/iscsi/, README "Records").
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      tgt qemu-utils jq \
 && rm -rf /var/lib/apt/lists/* \
 && dpkg-query -W -f='${Package} ${Version}\n' tgt > /tgt.version

# What the image was built from (/build-info/build.json; start.sh copies it
# to the data directory). The three arguments come from the CI workflow.
ARG BUILT_BY_REPOSITORY=unknown
ARG BUILT_BY_COMMIT=unknown
ARG BUILT_BY_RUN="by hand"
COPY --from=build-info record.sh /record.sh
RUN . /record.sh \
 && record_begin iscsi \
 && record_component "tgt" source=https://github.com/fujita/tgt \
      version="$(dpkg-query -W -f='${Version}' tgt)" \
 && record_write_build /build-info

COPY start.sh /start.sh
COPY iscsi-disk /usr/local/bin/iscsi-disk
RUN chmod 755 /usr/local/bin/iscsi-disk

ENTRYPOINT ["/bin/sh", "/start.sh"]
