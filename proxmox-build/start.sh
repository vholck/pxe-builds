#!/bin/sh
# Entrypoint of the proxmox image. PROXMOX_MODE picks what it does:
#   stage   prepare the installer for network boot and exit (stage.sh)
#   answer  serve answer files to the installer (answer.py); with
#           PROXMOX_ENABLED other than 1 it only logs that and sleeps
set -eu
case "${PROXMOX_MODE:-}" in
  stage)
    exec /bin/sh /stage.sh ;;
  answer)
    d=${PROXMOX_ANSWER_DIR:-/answers}
    # The directory (and its parent, the mount) owned by the host user, also
    # while the service is off, so the files can be put in place first:
    # Docker creates a missing bind-mount source as root
    mkdir -p "$d"
    for x in "$(dirname "$d")" "$d"; do
      if [ "$(stat -c %u "$x")" = 0 ]; then chown "${PUID:-500}:${PGID:-500}" "$x" 2>/dev/null || true; fi
    done
    if [ "${PROXMOX_ENABLED:-0}" != 1 ]; then
      echo "[proxmox-answer] PROXMOX_ENABLED=${PROXMOX_ENABLED:-0}: not started"
      exec sleep infinity
    fi
    # In another container's network namespace (network_mode: service:...):
    # when that container restarts, this one is left with only "lo". Exit
    # then, so the restart policy starts it again in the new namespace.
    python3 /answer.py &
    pid=$!
    trap 'kill "$pid" 2>/dev/null; wait "$pid"; exit 0' TERM INT
    while kill -0 "$pid" 2>/dev/null; do
      sleep 10 &
      wait $! || true
      if ! tail -n +3 /proc/net/dev | grep -qv '^ *lo:'; then
        echo "[proxmox-answer] network namespace has only lo (its owner restarted); exiting to rejoin it"
        kill "$pid"
        exit 1
      fi
    done
    wait "$pid" ;;
  *)
    echo "[proxmox] set PROXMOX_MODE to stage or answer" >&2
    exit 2 ;;
esac
