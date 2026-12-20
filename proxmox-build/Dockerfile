# check=skip=InvalidDefaultArgInFrom
# Proxmox VE network installation: one image, two modes (start.sh).
#   PROXMOX_MODE=stage   fetches a pinned Proxmox VE ISO and prepares it for
#                        network boot with proxmox-auto-install-assistant
#                        (stage.sh), then exits
#   PROXMOX_MODE=answer  serves answer files to the automated installer,
#                        picked by MAC address (answer.py)
# Built by .github/workflows/build-proxmox.yml; by hand:
#   set -a; . ./build.env; set +a; . build-info/settings.sh
#   docker build $(settings_args proxmox-build/Dockerfile | sed 's/^/--build-arg /') \
#     --build-context build-info=build-info -t local/pxe-proxmox proxmox-build
# Base image: name:tag@digest from build.env, without a default (build.env
# is its only source; hence the check skipped in the first line)
ARG IMAGE_DEBIAN_TRIXIE
FROM ${IMAGE_DEBIAN_TRIXIE}

# Proxmox's archive key for trixie, checked against the sha256 Proxmox
# publishes (wiki "Install Proxmox VE on Debian 13 Trixie").
ARG PROXMOX_KEY_URL=https://enterprise.proxmox.com/debian/proxmox-archive-keyring-trixie.gpg
ARG PROXMOX_KEY_SHA256=136673be77aba35dcce385b28737689ad64fd785a797e57897589aed08db6e45

# proxmox-auto-install-assistant: prepare-iso; xorriso is only a Recommends of
# it but is what prepare-iso runs. python3 for the answer server. jq for the
# image's records (build-info/proxmox-stage/ and build-info/proxmox-answer/,
# README "Records").
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      ca-certificates curl \
 && curl -fsSL -o /usr/share/keyrings/proxmox-archive-keyring.gpg "$PROXMOX_KEY_URL" \
 && echo "$PROXMOX_KEY_SHA256  /usr/share/keyrings/proxmox-archive-keyring.gpg" | sha256sum -c - \
 && printf '%s\n' 'Types: deb' 'URIs: http://download.proxmox.com/debian/pve' 'Suites: trixie' \
      'Components: pve-no-subscription' 'Signed-By: /usr/share/keyrings/proxmox-archive-keyring.gpg' \
      > /etc/apt/sources.list.d/pve.sources \
 && apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      proxmox-auto-install-assistant xorriso python3 jq \
 && rm -rf /var/lib/apt/lists/* \
 && proxmox-auto-install-assistant --version \
 && dpkg-query -W -f='${Package} ${Version}\n' proxmox-auto-install-assistant xorriso python3 > /proxmox.version

# What the image was built from, once per mode: the two modes run as two
# containers that write to different directories, and a record's "image"
# names its directory. stage.sh and start.sh copy them out. The three
# arguments come from the CI workflow.
ARG BUILT_BY_REPOSITORY=unknown
ARG BUILT_BY_COMMIT=unknown
ARG BUILT_BY_RUN="by hand"
COPY --from=build-info record.sh /record.sh
RUN . /record.sh \
 && record_begin proxmox-stage \
 && record_component "proxmox-auto-install-assistant" source='https://git.proxmox.com/?p=pve-installer.git' \
      version="$(dpkg-query -W -f='${Version}' proxmox-auto-install-assistant)" \
 && record_component "xorriso" source=https://www.gnu.org/software/xorriso/ \
      version="$(dpkg-query -W -f='${Version}' xorriso)" \
 && record_write_build /build-info/proxmox-stage \
 && record_begin proxmox-answer \
 && record_component "python3" source=https://github.com/python/cpython \
      version="$(dpkg-query -W -f='${Version}' python3)" \
 && record_write_build /build-info/proxmox-answer

COPY start.sh stage.sh answer.py /

ENTRYPOINT ["/bin/sh", "/start.sh"]
