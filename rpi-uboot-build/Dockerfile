FROM ubuntu:24.04

ENV DEBIAN_FRONTEND=noninteractive

# ── dependencies ──────────────────────────────────────────────────────────────
RUN apt-get update -qq && apt-get install -y -qq \
  bc \
  bison \
  flex \
  gcc \
  g++ \
  gcc-aarch64-linux-gnu \
  git \
  libgnutls28-dev \
  libssl-dev \
  make \
  python3 \
  python3-pyelftools \
  curl \
 && rm -rf /var/lib/apt/lists/*

# ── clone U-Boot ──────────────────────────────────────────────────────────────
RUN git clone --depth 1 --branch v2026.10 https://github.com/u-boot/u-boot.git /build/u-boot

# ── Trusted Firmware-A for the Pi 5 ───────────────────────────────────────────
# BL31, served as the Pi 5's armstub (build.sh, UBOOT_RPI5_ARMSTUB). The same
# pin as in rpi-uefi-build: RPI5_TFA_TAG and RPI5_TFA_COMMIT in build.env. The
# build fails when the tag no longer points at that commit.
ARG RPI5_TFA_REPO=https://github.com/ARM-software/arm-trusted-firmware.git
ARG RPI5_TFA_TAG
ARG RPI5_TFA_COMMIT
RUN git -c advice.detachedHead=false clone -q --depth 1 --branch "$RPI5_TFA_TAG" \
      "$RPI5_TFA_REPO" /build/arm-trusted-firmware && \
    got=$(git -C /build/arm-trusted-firmware rev-parse HEAD) && \
    if [ "$got" != "$RPI5_TFA_COMMIT" ]; then \
      echo "ERROR: TF-A $RPI5_TFA_TAG is $got, expected RPI5_TFA_COMMIT=$RPI5_TFA_COMMIT" >&2; exit 1; \
    fi

# ── upstream Linux device trees ───────────────────────────────────────────────
# Sources of the trees served as rpi/upstream/ (devicetree-rebasing, pinned in
# build.env; the same in rpi-uefi-build). The script comes from the named
# build context "dts" (dts/ at the repository root).
ARG RPI_DT_TAG
ARG RPI_DT_COMMIT
COPY --from=dts fetch-rpi-dts.sh /fetch-rpi-dts.sh
RUN sh /fetch-rpi-dts.sh "$RPI_DT_TAG" "$RPI_DT_COMMIT" /rpi-dts

# Source patches, applied by build.sh (see patches/README.md)
COPY patches/ /patches/
# Shared device tree sources (dts/ at the repository root), passed as the named
# build context "dts": docker build --build-context dts=<repo>/dts ...
COPY --from=dts . /dts/
COPY build.sh /build.sh
RUN chmod +x /build.sh
