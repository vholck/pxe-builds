# check=skip=InvalidDefaultArgInFrom
# Tools for build-extra-initrd.sh (Pi 5 extra initrd for Fedora CoreOS releases);
# assemble.sh also uses its python3 to read the release list.
# Used by .github/workflows/build-coreos.yml and for builds by hand, from the
# top of the repository (the base image comes from build.env):
#   set -a; . ./build.env; set +a; . build-info/settings.sh
#   docker build $(settings_args coreos-build/Dockerfile | sed 's/^/--build-arg /') -t coreos-build coreos-build
#   docker run --rm -v "$PWD/out:/out" coreos-build fedora-coreos 45.20261030.3.1 /out
# Base image: name:tag@digest from build.env, without a default (build.env
# is its only source; hence the check skipped in the first line)
ARG IMAGE_FEDORA
FROM ${IMAGE_FEDORA}

RUN dnf -q -y install cpio kmod rpm zstd findutils coreutils curl python3 && dnf clean all

COPY build-extra-initrd.sh /build-extra-initrd.sh

ENTRYPOINT ["/bin/bash", "/build-extra-initrd.sh"]
