#!/usr/bin/env python3
"""Fails when a tracked file holds a MAC address outside the example range.

Examples, docs, comments and tests use made-up MAC addresses only, from one
range (README, section "Example MAC addresses"):

- 02:00:00:00:00:xx, any machine. 02 sets the locally administered bit, so
  no network card is ever sold with such an address.
- <Raspberry Pi OUI>:00:00:xx, where an example needs a Pi's address (code
  that tells a Pi by the first three bytes, such as the ui's classify.go).
  Raspberry Pi's OUIs: b8:27:eb, dc:a6:32, e4:5f:01, 28:cd:c1, d8:3a:dd,
  2c:cf:67, 88:a2:9e, 98:fe:54.

xx numbers the machine: one machine keeps one address in a file, two
machines differ. Not addresses of a machine, and allowed everywhere:
00:00:00:00:00:00 (no address), ff:ff:ff:ff:ff:ff (broadcast) and
aa:bb:cc:dd:ee:ff (the form, as in "aa:bb:cc:dd:ee:ff or aa-bb-cc-dd-ee-ff").

Forms found: colon or hyphen separated, any case (02:00:00:00:00:01,
02-00-00-00-00-01, also inside names such as debian-02-00-00-00-00-01), and
twelve hex digits right after a word such as mac=, "MAC address:" or hwaddr.
A run of more or fewer than six two-digit groups (times, IPv6 addresses,
fingerprints) is not a MAC address; a bare twelve-digit hex string without
such a word (hashes, UUIDs) is not looked at.

ALLOW below lists the files and values that must stay as they are, each with
its reason. Run from the repository root; --self-test checks the matching.
Exits 1 and lists every address outside the range.
"""
import pathlib
import re
import subprocess
import sys

PI_OUIS = ("b8:27:eb", "dc:a6:32", "e4:5f:01", "28:cd:c1", "d8:3a:dd", "2c:cf:67", "88:a2:9e", "98:fe:54")
NOT_A_MACHINE = {"00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "aa:bb:cc:dd:ee:ff"}

# (path, address or None for the whole file): reason
ALLOW = {
    # The macaddr line of the Wi-Fi firmware's nvram file that brcmfmac falls
    # back to: the fact the include exists for, the same on every Pi 5.
    ("dts/rpi5-wifi-mac.dtsi", "b8:27:eb:74:f2:6c"): "Wi-Fi firmware's nvram fallback address",
    ("dts/README.md", "b8:27:eb:74:f2:6c"): "Wi-Fi firmware's nvram fallback address",
    ("UPSTREAM.md", "b8:27:eb:74:f2:6c"): "Wi-Fi firmware's nvram fallback address",
    ("README.md", "b8:27:eb:74:f2:6c"): "names the allowed address above",
    # The test that an address outside Raspberry Pi's blocks is not a Pi's:
    # QEMU's prefix, and the block next to one of Raspberry Pi's.
    ("ui-build/classify_pi_test.go", "52:54:00:00:00:01"): "not a Pi: QEMU's prefix",
    ("ui-build/classify_pi_test.go", "88:a2:9f:00:00:01"): "not a Pi: the block after 88:a2:9e",
}

HEX = "[0-9A-Fa-f]"
# A whole run of two-digit hex groups joined by ':' or '-', not inside a word
# or number ("mac:" before a run is fine: its "ac" follows a letter). find()
# keeps runs of exactly six groups with one separator throughout.
RUN = re.compile(rf"(?<![0-9A-Za-z]){HEX}{{2}}(?:[:-]{HEX}{{2}})+(?![0-9A-Za-z])")
BARE = re.compile(
    rf"(?i)(?:\bmac|hwaddr|\bether)(?:[ _]?addr(?:ess)?)?[\s=:\"'_-]{{1,3}}({HEX}{{12}})(?![0-9A-Za-z])")


def normal(text):
    digits = re.sub(r"[^0-9a-f]", "", text.lower())
    return ":".join(digits[i:i + 2] for i in range(0, 12, 2))


def find(line):
    """Every MAC address in the line, in colon form, lower case."""
    found = []
    for m in RUN.finditer(line):
        run = m.group(0)
        if len(run) == 17 and len(set(run[2::3])) == 1:
            found.append(normal(run))
    found += [normal(m.group(1)) for m in BARE.finditer(line)]
    return found


def in_range(mac):
    if mac in NOT_A_MACHINE:
        return True
    head, tail = mac[:8], mac[9:]
    if not tail.startswith("00:00:"):
        return False
    return head == "02:00:00" or head in PI_OUIS


def self_test():
    cases = {
        "02:00:00:00:00:01": ["02:00:00:00:00:01"],
        "ipxe/hosts/02-00-00-00-00-02.ipxe": ["02:00:00:00:00:02"],
        "debian-02-00-00-00-00-03 and DC:A6:32:00:00:04": ["02:00:00:00:00:03", "dc:a6:32:00:00:04"],
        "labels=map[arch:arm64 mac:2c:cf:67:00:00:05]": ["2c:cf:67:00:00:05"],
        "mac=52-54-00-12-34-56&arch=x86_64": ["52:54:00:12:34:56"],
        "hwaddr 525400123456": ["52:54:00:12:34:56"],
        "mac=b827eb000001,": ["b8:27:eb:00:00:01"],
        "MAC address: B827EBAABBCC.": ["b8:27:eb:aa:bb:cc"],
        # not MAC addresses
        "Dec  3 20:00:04 at 2026-12-03T20:00:04Z": [],
        "fe80::5054:ff:fe12:3456 and 2001:db8:0:0:0:0:0:1": [],
        "a:b:c:d:e:f and 1:2:3:4:5:6": [],
        "ab:cd:ef:01:23:45:67:89:ab:cd:ef:01:23:45:67:89": [],
        "ab:cd:ef:01:23:45:67": [],
        "commit 2de6d441bfd25a38d17209ee9d86b58bbf6e6101": [],
        "uuid=30303031-3030-3030-6162-636465663031": [],
        "mac=dc-a6-32-00-00-01&uuid=00d03115-0000-0000-1000-00009abcdef0": ["dc:a6:32:00:00:01"],
        "serial 10000000abcdef01, sha256 0123456789abcdef0123": [],
        "iqn.2026-11.pxe.stack and 12-34-56-78": [],
    }
    bad = 0
    for line, want in cases.items():
        got = find(line)
        if got != want:
            print(f"self-test: {line!r}: found {got}, expected {want}", file=sys.stderr)
            bad = 1
    for mac, want in {"02:00:00:00:00:ff": True, "b8:27:eb:00:00:07": True,
                      "88:a2:9e:00:00:01": True, "02:00:00:00:01:00": False,
                      "2c:cf:67:12:34:56": False, "52:54:00:00:00:10": False,
                      "00:00:5e:00:53:01": False}.items():
        if in_range(mac) != want:
            print(f"self-test: in_range({mac}) is {not want}", file=sys.stderr)
            bad = 1
    if not bad:
        print(f"self-test: {len(cases)} lines and 7 addresses as expected")
    return bad


def main():
    if sys.argv[1:] == ["--self-test"]:
        return self_test()
    me = pathlib.Path(__file__).resolve()
    files = subprocess.run(["git", "ls-files", "-z"], capture_output=True, check=True).stdout
    problems, used = [], set()
    for name in files.decode().split("\0"):
        path = pathlib.Path(name)
        if not name or not path.is_file() or path.resolve() == me:
            continue
        data = path.read_bytes()
        if b"\0" in data:
            continue  # binary
        if (name, None) in ALLOW:
            used.add((name, None))
            continue
        for number, line in enumerate(data.decode("utf-8", "replace").splitlines(), 1):
            for mac in find(line):
                if in_range(mac):
                    continue
                if (name, mac) in ALLOW:
                    used.add((name, mac))
                    continue
                problems.append(f"{name}:{number}: MAC address {mac} is outside the example range "
                                "(02:00:00:00:00:xx, or a Raspberry Pi OUI followed by 00:00:xx)")
    for entry in sorted(set(ALLOW) - used, key=str):
        problems.append(f"{entry[0]}: allow-list entry {entry[1] or '(whole file)'} matches nothing; remove it")
    for p in problems:
        print(f"Error: {p}", file=sys.stderr)
    if problems:
        return 1
    print(f"MAC addresses: all in the example range or allowed ({len(used)} allow-list entries used)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
