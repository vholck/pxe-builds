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
    # build-info/proxmox-answer/ in the answer directory: what this image was
    # built from (build.json) and the settings of this start (settings.json),
    # for monitoring and web pages. Also while the service is off. In a
    # subshell and guarded: a failure never stops the service. The server
    # only reads <name>.toml files, so the directory is never served.
    write_records() (
      # shellcheck source=build-info/record.sh
      . /record.sh
      RECORD_OWNER="${PUID:-500}:${PGID:-500}"
      record_begin proxmox-answer
      record_install_build /build-info/proxmox-answer/build.json "$d/build-info/proxmox-answer"
      if [ "${PROXMOX_ENABLED:-0}" = 1 ]; then on="the server runs"; else on="not started"; fi
      record_setting PROXMOX_ENABLED "${PROXMOX_ENABLED:-0}" 0 "$on"
      record_setting PROXMOX_ANSWER_DIR "$d" /answers
      record_setting PROXMOX_ANSWER_PORT "${PROXMOX_ANSWER_PORT:-8081}" 8081
      case "${PROXMOX_ANSWER_LOG:-1}" in
        0) log="only errors are logged" ;;
        2) log="each request is logged with its body" ;;
        *) log="each request is logged with the file served" ;;
      esac
      record_setting PROXMOX_ANSWER_LOG "${PROXMOX_ANSWER_LOG:-1}" 1 "$log"
      record_setting PUID "${PUID:-500}" 500
      record_setting PGID "${PGID:-500}" 500
      record_write_settings "$d/build-info/proxmox-answer"
    )
    write_records || echo "[proxmox-answer] could not write the records in $d/build-info/proxmox-answer" >&2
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
