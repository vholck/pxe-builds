#!/usr/bin/env python3
"""Check that every patch file is named in UPSTREAM.md and UPSTREAM-TRACKING.md.

CLAUDE.md: a commit that adds, changes or removes a patch updates its row in
both files. This finds a patch that has no row: for every *.patch below an
image's patches/ directory and below tfa/patches/, its short name (`0004`,
`rpi5/0022`, `common/0003`, or the path `tfa/patches/0001`) must occur in the
sections of each file that are about that image. Short names are read from
backticks and from patch paths; "`rpi5/0001` to `rpi5/0014`" and
"`rpi5/0001`, `0003`, `0006` to `0010`" name every number in the range or
list. Run from anywhere: python3 .github/scripts/check-patch-rows.py
"""

import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]

# Patches known to have no row yet in one of the files, as
# ("UPSTREAM-TRACKING.md", "<image>/patches/<dir>/<file>.patch"). Each entry
# is visible debt: add the row and remove the entry. Empty today. The check
# fails when an entry is no longer needed.
ALLOW_MISSING = set()

# Per image: the sections (heading prefixes) of each file that speak about its
# patches, and the prefixes its patches are named with there ("" = a bare
# number such as `0004`; "<dir>/" is added for patches in a subdirectory).
IMAGES = {
    "ipxe-build/patches": {
        "UPSTREAM.md": ["## iPXE (ipxe-build)"],
        "UPSTREAM-TRACKING.md": ["## iPXE"],
        "prefixes": ["", "ipxe-build/patches/"],
    },
    "rpi-uboot-build/patches": {
        "UPSTREAM.md": ["## U-Boot"],
        "UPSTREAM-TRACKING.md": ["## U-Boot"],
        "prefixes": ["", "rpi-uboot-build/patches/"],
    },
    "rpi-uefi-build/patches": {
        "UPSTREAM.md": ["## EDK2", "## iPXE as a driver", "## Raspberry Pi firmware configuration"],
        "UPSTREAM-TRACKING.md": ["## EDK2", "## iPXE"],
        "prefixes": ["", "rpi-uefi-build/patches/"],
    },
    "nfs-build/patches": {
        "UPSTREAM.md": ["## nfs-ganesha (nfs service)"],
        "UPSTREAM-TRACKING.md": ["## NFS-Ganesha"],
        "prefixes": ["", "nfs-build/patches/"],
    },
    "tfa/patches": {
        # the Trusted Firmware-A row of "Pinned versions" names them as `0001`
        "UPSTREAM.md": ["## Pinned versions", "## U-Boot", "## EDK2"],
        "UPSTREAM-TRACKING.md": ["## "],
        "prefixes": ["tfa/patches/"],
        "bare_in": {"UPSTREAM.md": ["## Pinned versions"]},
    },
}

TOKEN = re.compile(
    r"`((?:[\w.-]+/)*)(\d{4})`"  # `0004`, `rpi5/0022`, `tfa/patches/0001`
    r"|\b((?:ipxe-build|nfs-build|rpi-uboot-build|rpi-uefi-build|tfa)/patches/(?:[\w-]+/)?)(\d{4})"
)
JOIN = re.compile(r"^\s*(?:,|and|,\s*and|to|\+)\s*$")
RANGE = re.compile(r"^\s*to\s*$")


def sections(text):
    """[(heading, body)] split at '## ' headings."""
    out, head, body = [], "", []
    for line in text.splitlines():
        if line.startswith("## "):
            out.append((head, body))
            head, body = line, []
        else:
            body.append(line)
    out.append((head, body))
    return out


def names(lines):
    """Set of (prefix, number) named in the lines."""
    found = set()
    for line in lines:
        prev = None  # (prefix, number, end)
        for m in TOKEN.finditer(line):
            prefix = m.group(1) if m.group(2) else m.group(3)
            num = int(m.group(2) or m.group(4))
            if prev is not None:
                between = line[prev[2]:m.start()]
                if JOIN.match(between):
                    if not prefix:
                        prefix = prev[0]  # `rpi5/0001`, `0003`: same directory
                    if RANGE.match(between) and prefix == prev[0]:
                        for n in range(prev[1] + 1, num):
                            found.add((prefix, n))
            found.add((prefix, num))
            prev = (prefix, num, m.end())
    return found


def main():
    docs = {name: sections((ROOT / name).read_text(encoding="utf-8"))
            for name in ("UPSTREAM.md", "UPSTREAM-TRACKING.md")}
    missing = []
    used_allow = set()
    for base, spec in IMAGES.items():
        for patch in sorted((ROOT / base).rglob("*.patch")):
            rel = patch.relative_to(ROOT / base)
            sub = "" if len(rel.parts) == 1 else "/".join(rel.parts[:-1]) + "/"
            m = re.match(r"(\d{4})", rel.name)
            if not m:
                missing.append(f"{base}/{rel.as_posix()}: file name does not start with a 4-digit number")
                continue
            num = int(m.group(1))
            wanted = {p + sub for p in spec["prefixes"]}
            for doc, heads in ((d, spec[d]) for d in docs):
                bare_heads = spec.get("bare_in", {}).get(doc, [])
                ok = False
                for head, body in docs[doc]:
                    in_scope = any(head.startswith(h) for h in heads)
                    bare_ok = any(head.startswith(h) for h in bare_heads)
                    if not (in_scope or bare_ok):
                        continue
                    accept = set(wanted) if in_scope else set()
                    if bare_ok:
                        accept.add(sub)
                    if any((p, num) in names(body) for p in accept):
                        ok = True
                        break
                key = (doc, f"{base}/{rel.as_posix()}")
                if not ok:
                    if key in ALLOW_MISSING:
                        used_allow.add(key)
                    else:
                        missing.append(f"{key[1]}: not named in {doc} (sections {', '.join(heads)})")
    for key in sorted(ALLOW_MISSING - used_allow):
        missing.append(f"{key[1]}: on the allow-list for {key[0]} but named there now; remove the entry")
    for line in missing:
        print(f"check-patch-rows: {line}", file=sys.stderr)
    if missing:
        return 1
    print(f"check-patch-rows: every patch is named in UPSTREAM.md and UPSTREAM-TRACKING.md"
          f"{f' ({len(used_allow)} allowed gaps)' if used_allow else ''}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
