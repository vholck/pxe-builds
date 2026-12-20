# check=skip=InvalidDefaultArgInFrom
# Build environment for U-Boot of the Pi 3, Pi 4 and Pi 5 (build.sh).
# Base image: name:tag@digest from build.env, without a default (build.env
# is its only source; hence the check skipped in the first line)
ARG IMAGE_UBUNTU_2404
FROM ${IMAGE_UBUNTU_2404}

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
  jq \
 && rm -rf /var/lib/apt/lists/*

# require_settings (build-info/settings.sh, named build context "build-info"):
# the steps below that take build settings as ARG stop, naming them, when one
# is not given. The ARGs have no defaults: their values are in build.env.
COPY --from=build-info settings.sh /settings.sh

# ── clone U-Boot ──────────────────────────────────────────────────────────────
# The release pinned by UBOOT_TAG and UBOOT_COMMIT in build.env. The build
# fails when the tag no longer points at that commit.
ARG UBOOT_TAG
ARG UBOOT_COMMIT
RUN . /settings.sh && require_settings UBOOT_TAG UBOOT_COMMIT && \
    git -c advice.detachedHead=false clone -q --depth 1 --branch "$UBOOT_TAG" \
      https://github.com/u-boot/u-boot.git /build/u-boot && \
    got=$(git -C /build/u-boot rev-parse HEAD) && \
    if [ "$got" != "$UBOOT_COMMIT" ]; then \
      echo "ERROR: U-Boot $UBOOT_TAG is $got, expected UBOOT_COMMIT=$UBOOT_COMMIT" >&2; exit 1; \
    fi

# ── Trusted Firmware-A for the Pi 4 and Pi 5 ──────────────────────────────────
# BL31, served as the armstub of a Pi 4 and a Pi 5 (build.sh, UBOOT_RPI4_ARMSTUB
# and UBOOT_RPI5_ARMSTUB). The same
# pin as in rpi-uefi-build: RPI5_TFA_TAG and RPI5_TFA_COMMIT in build.env. The
# build fails when the tag no longer points at that commit.
ARG RPI5_TFA_REPO=https://github.com/ARM-software/arm-trusted-firmware.git
ARG RPI5_TFA_TAG
ARG RPI5_TFA_COMMIT
RUN . /settings.sh && require_settings RPI5_TFA_TAG RPI5_TFA_COMMIT && \
    git -c advice.detachedHead=false clone -q --depth 1 --branch "$RPI5_TFA_TAG" \
      "$RPI5_TFA_REPO" /build/arm-trusted-firmware && \
    got=$(git -C /build/arm-trusted-firmware rev-parse HEAD) && \
    if [ "$got" != "$RPI5_TFA_COMMIT" ]; then \
      echo "ERROR: TF-A $RPI5_TFA_TAG is $got, expected RPI5_TFA_COMMIT=$RPI5_TFA_COMMIT" >&2; exit 1; \
    fi
# The Pi 4 platform patches the device tree and needs TF-A's libfdt submodule.
RUN git -C /build/arm-trusted-firmware submodule update -q --init --depth 1 contrib/dtc
# Source patches for Trusted Firmware-A, shared with rpi-uefi-build: tfa/patches
# at the repository root, passed as the named build context "tfa"
# (docker build --build-context tfa=<repo>/tfa ...). One that no longer applies
# fails the build. /tfa-patches.applied lists them in the order applied, for
# the build record (build.sh).
COPY --from=tfa patches/ /tfa-patches/
RUN : > /tfa-patches.applied && \
    for p in /tfa-patches/*.patch; do \
      [ -f "$p" ] || continue; \
      git -C /build/arm-trusted-firmware apply --check "$p" || { \
        echo "ERROR: $(basename "$p") does not apply to Trusted Firmware-A $RPI5_TFA_TAG; upstream changed" >&2; exit 1; }; \
      git -C /build/arm-trusted-firmware apply "$p"; \
      echo "applied $(basename "$p") (Trusted Firmware-A)"; \
      basename "$p" >> /tfa-patches.applied; \
    done

# ── upstream Linux device trees ───────────────────────────────────────────────
# Sources of the trees served as rpi/upstream/ (devicetree-rebasing, pinned in
# build.env; the same in rpi-uefi-build). The script comes from the named
# build context "dts" (dts/ at the repository root).
ARG RPI_DT_TAG
ARG RPI_DT_COMMIT
COPY --from=dts fetch-rpi-dts.sh /fetch-rpi-dts.sh
RUN . /settings.sh && require_settings RPI_DT_TAG RPI_DT_COMMIT && \
    sh /fetch-rpi-dts.sh "$RPI_DT_TAG" "$RPI_DT_COMMIT" /rpi-dts

# Source patches, applied by build.sh (see patches/README.md)
COPY patches/ /patches/
# Shared device tree sources (dts/ at the repository root), passed as the named
# build context "dts": docker build --build-context dts=<repo>/dts ...
COPY --from=dts . /dts/
# Functions that write build-info/rpi-uboot/build.json (needs jq): record.sh
# from build-info/ at the repository root, passed as the named build context
# "build-info" (docker build --build-context build-info=<repo>/build-info ...).
COPY --from=build-info record.sh /record.sh
COPY build.sh /build.sh
COPY add-serial.sh /add-serial.sh
RUN chmod +x /build.sh
