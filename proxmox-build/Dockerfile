# Proxmox VE network installation: one image, two modes (start.sh).
#   PROXMOX_MODE=stage   fetches a pinned Proxmox VE ISO and prepares it for
#                        network boot with proxmox-auto-install-assistant
#                        (stage.sh), then exits
#   PROXMOX_MODE=answer  serves answer files to the automated installer,
#                        picked by MAC address (answer.py)
# Built by .github/workflows/build-proxmox.yml; by hand:
#   docker build -t local/pxe-proxmox proxmox-build
FROM debian:trixie-slim

# Proxmox's archive key for trixie, checked against the sha256 Proxmox
# publishes (wiki "Install Proxmox VE on Debian 13 Trixie").
ARG PROXMOX_KEY_URL=https://enterprise.proxmox.com/debian/proxmox-archive-keyring-trixie.gpg
ARG PROXMOX_KEY_SHA256=136673be77aba35dcce385b28737689ad64fd785a797e57897589aed08db6e45

# proxmox-auto-install-assistant: prepare-iso; xorriso is only a Recommends of
# it but is what prepare-iso runs. python3 for the answer server.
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
      proxmox-auto-install-assistant xorriso python3 \
 && rm -rf /var/lib/apt/lists/* \
 && proxmox-auto-install-assistant --version \
 && dpkg-query -W -f='${Package} ${Version}\n' proxmox-auto-install-assistant xorriso python3 > /proxmox.version

COPY start.sh stage.sh answer.py /

ENTRYPOINT ["/bin/sh", "/start.sh"]
