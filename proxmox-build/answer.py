#!/usr/bin/env python3
"""Answer server for the Proxmox VE automated installer.

The installer (proxmox-fetch-answer, mode "http") POSTs a JSON description of
the machine to the answer URL and expects the answer file (TOML) back. This
server picks the file by the machine's identity:

  1. answers/<mac>.toml        for each MAC address in the request, written
                               lower case with dashes (02-00-00-00-00-01.toml)
  2. answers/<uuid>.toml       the DMI system UUID, lower case
  3. answers/<serial>.toml     the DMI system serial number, as sent (only
                               letters, digits, '.', '_' and '-' are used)
  4. answers/default.toml      when it exists
and answers 404 otherwise (the installer then stops with an error).

Guard against a second installation: when the answer file sets
  [post-installation-webhook]
  url = "http://<this server>:8081/installed"
the installer reports a finished installation there, and the server writes
installed/<mac> (time and host name) for each MAC address in that report.
Later answer requests from that machine get 409 and the installer stops
without touching the disk, until installed/<mac> is deleted. This matters when
the machine boots from the network again after the installation and still
matches the installer's boot entry.

MAC addresses are taken from every string in the request that looks like one,
so a change of the field names between installer versions does not break the
match. Files are read at each request: no restart after editing them.

Environment:
  PROXMOX_ANSWER_PORT   port to listen on (default 8081)
  PROXMOX_ANSWER_DIR    directory with the answer files (default /answers)
  PUID, PGID            owner of what it writes (installed/), default 500
  PROXMOX_ANSWER_LOG    1 (default): log each request with the file served;
                        2: also log the request body
"""
import json
import os
import time
import re
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

# A variable that is set but empty counts as not set, as in the shell scripts
# of the other images (${VAR:-default}): a compose file that passes
# "VAR: ${VAR}" with nothing in the env file gives an empty string.
PORT = int(os.environ.get("PROXMOX_ANSWER_PORT") or "8081")
ADIR = os.environ.get("PROXMOX_ANSWER_DIR") or "/answers"
LOG = os.environ.get("PROXMOX_ANSWER_LOG") or "1"
# Owner of what the server writes (installed/): the user who edits the answer
# files on the host, not the container's root
PUID = int(os.environ.get("PUID") or "500")
PGID = int(os.environ.get("PGID") or "500")


def own(path):
    if os.geteuid() == 0:
        os.chown(path, PUID, PGID)
MAX_BODY = 1 << 20

MAC_RE = re.compile(r"^[0-9a-fA-F]{2}([:-][0-9a-fA-F]{2}){5}$")
SAFE_RE = re.compile(r"^[A-Za-z0-9._-]{1,128}$")
# Placeholder values firmware puts into DMI fields; never a file name
DMI_JUNK = {
    "", "none", "default string", "to be filled by o.e.m.", "system serial number",
    "not specified", "not applicable", "0", "00000000-0000-0000-0000-000000000000",
    "03000200-0400-0500-0006-000700080009", "ffffffff-ffff-ffff-ffff-ffffffffffff",
}


def log(msg):
    print(f"[proxmox-answer] {msg}", file=sys.stderr, flush=True)


def walk(obj, path=()):
    """Yield (path, value) for every string in a JSON value."""
    if isinstance(obj, dict):
        for k, v in obj.items():
            yield from walk(v, path + (str(k).lower(),))
    elif isinstance(obj, list):
        for v in obj:
            yield from walk(v, path)
    elif isinstance(obj, str):
        yield path, obj


def candidates(info):
    """File names (without .toml) to try, most specific first."""
    macs, uuids, serials = [], [], []
    for path, val in walk(info):
        v = val.strip()
        if MAC_RE.match(v):
            m = v.lower().replace(":", "-")
            if m != "00-00-00-00-00-00" and m not in macs:
                macs.append(m)
            continue
        if "dmi" not in path or v.lower() in DMI_JUNK:
            continue
        # system UUID and serial only (not the board's or the chassis')
        if path[-1] == "uuid" and "system" in path:
            u = v.lower()
            if SAFE_RE.match(u) and u not in uuids:
                uuids.append(u)
        elif path[-1] in ("serial", "serial_number", "serial-number") and "system" in path:
            if SAFE_RE.match(v) and v not in serials:
                serials.append(v)
    return macs + uuids + serials, macs


class Handler(BaseHTTPRequestHandler):
    server_version = "proxmox-answer"

    def log_message(self, fmt, *args):  # the default logs every request twice
        pass

    def reply(self, code, body, ctype="text/plain; charset=utf-8"):
        data = body.encode() if isinstance(body, str) else body
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        # Health check and a hint for people who open the URL in a browser
        self.reply(200, "Proxmox VE answer server: the installer POSTs here.\n")

    def do_POST(self):
        peer = self.client_address[0]
        installed = self.path.rstrip("/").endswith("/installed")
        try:
            n = int(self.headers.get("Content-Length") or 0)
        except ValueError:
            n = -1
        if n <= 0 or n > MAX_BODY:
            log(f"{peer}: bad Content-Length {self.headers.get('Content-Length')!r}")
            return self.reply(400, "bad request\n")
        raw = self.rfile.read(n)
        try:
            info = json.loads(raw)
        except ValueError:
            log(f"{peer}: body is not JSON")
            return self.reply(400, "body is not JSON\n")
        if LOG == "2":
            log(f"{peer}: request {raw.decode(errors='replace')}")
        names, macs = candidates(info)
        idir = os.path.join(ADIR, "installed")
        if installed:
            fqdn = ""
            for path, val in walk(info):
                if path and path[-1] == "fqdn":
                    fqdn = val
                    break
            try:
                os.makedirs(idir, exist_ok=True)
                own(idir)
                for m in macs:
                    with open(os.path.join(idir, m), "w") as fh:
                        fh.write(f"{time.strftime('%Y-%m-%d %H:%M:%S %Z')} {fqdn}\n")
                    own(os.path.join(idir, m))
            except OSError as e:
                log(f"{peer}: cannot record the installation: {e}")
                return self.reply(500, "cannot record the installation\n")
            log(f"{peer}: installation finished ({fqdn or 'no fqdn'}), recorded for {' '.join(macs) or 'no MAC'}")
            return self.reply(200, "recorded\n")
        for m in macs:
            f = os.path.join(idir, m)
            if os.path.exists(f):
                with open(f) as fh:
                    when = fh.read().strip()
                log(f"{peer}: {m} was installed ({when}); refused. Delete installed/{m} to install again")
                return self.reply(409, f"Proxmox VE was already installed on this machine ({when}).\n"
                                       f"Delete installed/{m} on the answer server to install again.\n")
        for name in names + ["default"]:
            f = os.path.join(ADIR, name + ".toml")
            try:
                with open(f, "rb") as fh:
                    body = fh.read()
            except FileNotFoundError:
                continue
            except OSError as e:
                log(f"{peer}: cannot read {f}: {e}")
                return self.reply(500, "cannot read the answer file\n")
            if LOG != "0":
                log(f"{peer}: MACs {' '.join(macs) or 'none'} -> {name}.toml")
            return self.reply(200, body, "application/toml")
        log(f"{peer}: no answer file for {' '.join(names) or 'this machine'} and no default.toml")
        return self.reply(404, "no answer file for this machine\n")


def main():
    os.makedirs(ADIR, exist_ok=True)
    httpd = ThreadingHTTPServer(("", PORT), Handler)
    log(f"listening on port {PORT}, answer files in {ADIR}")
    httpd.serve_forever()


if __name__ == "__main__":
    main()
