#!/bin/sh
# Entry point of the smb image. Serves the host directory mounted at /srv/smb
# as the read-only SMB share "install" on port 445:
#   /srv/smb/<name>/      contents of an installation ISO (Windows: setup.exe,
#                         sources/install.wim, ...)
#   /srv/smb/unattend/    answer files (autounattend.xml) for Windows Setup
# Clients connect as \\<server>\install with SMB_USER and SMB_PASSWORD
# (default install/install).
# Windows refuses guest access to SMB2/3 shares by default (and Windows 11
# 24H2 and Server 2025 require signing, which a guest session cannot do), so
# the share has a user and password, not guest access. The share is
# read-only; the password keeps out nobody who can read the boot server's
# HTTP files, it only satisfies Windows.
# LAN_SUBNET (or SMB_CLIENTS) must be set: who may connect.
set -eu

DATA=/srv/smb
PUID=${PUID:-500}
PGID=${PGID:-500}

# The data directories, owned by the host user (Docker creates a missing
# bind-mount source as root). Also while the service is off, so media can be
# put in place before it is on.
for d in "$DATA" "$DATA/unattend"; do
  mkdir -p "$d"
  if [ "$(stat -c %u "$d")" = 0 ]; then chown "$PUID:$PGID" "$d"; fi
done

# build-info/smb/ in the data directory: what this image was built from
# (build.json) and the settings of this start (settings.json), for monitoring
# and web pages. Also while the service is off. In a subshell and guarded: a
# failure never stops the service. The data directory is the share, so
# clients can read these files too; the password is recorded only as set or
# not set.
write_records() (
  # shellcheck source=build-info/record.sh
  . /record.sh
  RECORD_OWNER="$PUID:$PGID"
  record_begin smb
  record_install_build /build-info/build.json "$DATA/build-info/smb"
  if [ "${SMB_ENABLED:-0}" = 1 ]; then on="the server runs"; else on="not started"; fi
  record_setting SMB_ENABLED "${SMB_ENABLED:-0}" 0 "$on"
  if [ -n "${SMB_CLIENTS:-}" ]; then
    record_setting SMB_CLIENTS "$SMB_CLIENTS" "" "these may connect"
    record_setting LAN_SUBNET "${LAN_SUBNET:-}" "" "not used: SMB_CLIENTS is set"
  elif [ -n "${LAN_SUBNET:-}" ]; then
    record_setting SMB_CLIENTS "" "" "not set: the LAN subnet may connect"
    record_setting LAN_SUBNET "$LAN_SUBNET" "" "these may connect"
  else
    record_setting SMB_CLIENTS "" "" "not set, nor LAN_SUBNET: the server cannot start"
    record_setting LAN_SUBNET "" "" "not set, nor SMB_CLIENTS: the server cannot start"
  fi
  record_setting SMB_USER "${SMB_USER:-install}" install
  # Not set: the image's default password is used
  record_secret SMB_PASSWORD "${SMB_PASSWORD:-}"
  record_setting SMB_LOG_LEVEL "${SMB_LOG_LEVEL:-1}" 1
  record_setting PUID "$PUID" 500
  record_setting PGID "$PGID" 500
  record_write_settings "$DATA/build-info/smb"
)
write_records || echo "[smb] could not write the records in $DATA/build-info/smb" >&2

if [ "${SMB_ENABLED:-0}" != 1 ]; then
  echo "[smb] SMB_ENABLED=${SMB_ENABLED:-0}: not started"
  exec sleep infinity
fi

clients=${SMB_CLIENTS:-${LAN_SUBNET:?set LAN_SUBNET (or SMB_CLIENTS): the network allowed to connect}}
user=${SMB_USER:-install}
# A default password: it guards nothing the boot server does not already hand
# out (the install script that runs "net use" is served over HTTP).
pass=${SMB_PASSWORD:-install}

# hosts allow: a.b.c.d/n becomes a.b.c.d/netmask (the form smb.conf(5) documents)
allow=""
for c in $(echo "$clients" | tr ',' ' '); do
  case "$c" in
    */*.*) ;;                                   # already network/netmask
    */*) n=${c#*/}; m=""; i=0
         while [ $i -lt 4 ]; do
           b=$(( n >= 8 ? 8 : (n > 0 ? n : 0) )); n=$(( n - b ))
           m="$m${m:+.}$(( 256 - (1 << (8 - b)) ))"; i=$((i + 1))
         done
         c="${c%/*}/$m" ;;
  esac
  allow="$allow $c"
done

# The account the clients log in with: the host user's uid, so smbd reads the
# files as their owner. Made again at every start; the password database
# lives only in the container.
if ! id "$user" >/dev/null 2>&1; then
  groupadd -o -g "$PGID" "$user" 2>/dev/null || true
  useradd -M -o -u "$PUID" -g "$PGID" -d /nonexistent -s /usr/sbin/nologin "$user"
fi

mkdir -p /etc/samba /run/samba /var/lib/samba/private /var/cache/samba /var/log/samba
cat > /etc/samba/smb.conf <<EOF
# Written by start.sh at every start; settings come from the container's variables.
[global]
   server role = standalone server
   server string = install media
   workgroup = WORKGROUP
   # SMB over TCP 445 only: no NetBIOS name service (nmbd), no port 139
   disable netbios = yes
   smb ports = 445
   # Windows PE of Windows 10 and newer speaks SMB 3.1.1; no SMB1
   server min protocol = SMB2_10
   security = user
   map to guest = never
   restrict anonymous = 2
   passdb backend = tdbsam:/var/lib/samba/private/passdb.tdb
   # Signing when the client asks for it (Windows 11 24H2 and Server 2025
   # require it); no encryption required (it costs speed on a read-only share)
   server signing = default
   hosts allow =$allow 127.0.0.1
   hosts deny = ALL
   load printers = no
   printing = bsd
   printcap name = /dev/null
   disable spoolss = yes
   log level = ${SMB_LOG_LEVEL:-1}
   # Large sequential reads (install.wim): sendfile and asynchronous reads
   use sendfile = yes
   aio read size = 1

[install]
   path = $DATA
   read only = yes
   browseable = yes
   valid users = $user
   follow symlinks = no
   # The files keep the modes they were unpacked with (no execute bits);
   # Windows refuses to run setup.exe from the share without this
   acl allow execute always = yes
EOF

printf '%s\n%s\n' "$pass" "$pass" | smbpasswd -s -a "$user" >/dev/null
testparm -s --suppress-prompt >/dev/null

printf '[smb] %s; share \\\\<this server>\\install = %s (read-only), user %s, for%s\n' "$(cat /samba.version)" "$DATA" "$user" "$allow"

# smbd in the foreground, log to stdout; it forks one process per client.
rm -f /run/samba/smbd.pid
smbd --foreground --no-process-group --debug-stdout &
pid=$!

# smbd ends its clients and itself on SIGTERM.
stop_smbd() {
  kill "$pid" 2>/dev/null || true
  n=0
  while kill -0 "$pid" 2>/dev/null && [ $n -lt 25 ]; do
    sleep 0.2
    n=$((n + 1))
  done
  if kill -0 "$pid" 2>/dev/null; then
    echo "[smb] smbd did not end; killing it" >&2
    kill -KILL "$pid" 2>/dev/null || true
  fi
  wait "$pid" 2>/dev/null || true
}
on_term() {
  trap '' TERM INT
  echo "[smb] stopping"
  [ -z "${sleeper:-}" ] || kill "$sleeper" 2>/dev/null || true
  stop_smbd
  exit 0
}
trap on_term TERM INT

# Same watch as the nfs and iscsi images: when the container whose network
# this one shares (network_mode: service:dnsmasq) restarts by itself, only
# "lo" is left here. Exit then; the restart policy starts it in the new one.
while kill -0 "$pid" 2>/dev/null; do
  sleep 10 &
  sleeper=$!
  wait "$sleeper" || true
  sleeper=
  if ! tail -n +3 /proc/net/dev | grep -qv '^ *lo:'; then
    echo "[smb] shared network gone (its container restarted); restarting to rejoin it"
    trap '' TERM INT
    stop_smbd
    exit 1
  fi
done
wait "$pid"
