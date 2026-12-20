# check=skip=InvalidDefaultArgInFrom
# Stage 1 compiles iPXE (in CI). Stage 2 is the small image that runs on the boot
# host and only copies the prebuilt files into place.
# By hand, from the top of the repository (the settings come from build.env):
#   set -a; . ./build.env; set +a; . build-info/settings.sh
#   docker build $(settings_args ipxe-build/Dockerfile | sed 's/^/--build-arg /') \
#     --build-context build-info=build-info -t local/ipxe-build ipxe-build

# Base images: name:tag@digest from build.env, without a default (build.env
# is their only source; hence the check skipped in the first line)
ARG IMAGE_DEBIAN_BOOKWORM
ARG IMAGE_ALPINE

FROM ${IMAGE_DEBIAN_BOOKWORM} AS build

# jq: build-ipxe.sh writes build-info/ipxe/build.json with record.sh
RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential git ca-certificates openssl perl mtools liblzma-dev \
    gcc-aarch64-linux-gnu binutils-aarch64-linux-gnu \
    genisoimage isolinux syslinux-common cpio jq \
    && rm -rf /var/lib/apt/lists/*

# Build settings, without defaults: their values are in build.env, which CI
# passes (.github/workflows/build-ipxe.yml). This list is the one list of
# iPXE's settings: the workflow passes, and fingerprints, every build.env
# setting declared here as ARG. build-ipxe.sh fails when one is not given.
ARG IPXE_REF
ARG IPXE_PRODUCT_NAME
ARG IPXE_KEYBOARD_MAP
ARG IPXE_ON_FAILURE
ARG IPXE_IPV6
ARG IPXE_SERIAL_CONSOLE
ARG IPXE_TRUST_NETBOOTXYZ
ARG IPXE_TLS_MAX
ARG IPXE_DEBUG
ARG IPXE_BUILD_TAG
ARG BUILD_EXTRA_IPXE_ARTIFACTS
ARG BUILD_OPTIONAL_IPXE_MEDIA
# built_by of build-info/ipxe/build.json; the CI workflow passes them
ARG BUILT_BY_REPOSITORY=unknown
ARG BUILT_BY_COMMIT=unknown
ARG BUILT_BY_RUN="by hand"

# record.sh and settings.sh from build-info/ at the top of the repository
# (named build context)
COPY --from=build-info record.sh settings.sh /
COPY build-ipxe.sh autoexec.ipxe /build/
COPY certs/ /build/certs/
COPY patches/ /build/patches/
RUN sh /build/build-ipxe.sh

FROM ${IMAGE_ALPINE}

# jq and record.sh: stage.sh writes build-info/ipxe/settings.json at each start
RUN apk add --no-cache jq
COPY --from=build-info record.sh /record.sh
COPY --from=build /artifacts/ /assets/tftp/
COPY tftp/ /assets/tftp/
COPY dnsmasq.conf /assets/dnsmasq.conf
COPY stage.sh /stage.sh

ENTRYPOINT ["/bin/sh", "/stage.sh"]
