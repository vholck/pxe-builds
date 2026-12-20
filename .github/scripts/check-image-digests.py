#!/usr/bin/env python3
"""Check that every base image is pinned by digest, and that each pin has one value.

build.env ("Base images") holds the images the Dockerfiles start FROM, as
name:tag@sha256:<digest> (the tag for the reader, the digest of the
multi-architecture index for the pull). This fails when:

1. A FROM of a tracked Dockerfile names an image directly, or a variable that
   is not a build.env setting declared as ARG before the first FROM. Allowed:
   scratch, an earlier stage of the same Dockerfile, ${NAME} or $NAME.
2. A build.env setting used in a FROM, or any setting named IMAGE_*, is not
   name:tag@sha256:<64 hex digits>.
3. One name:tag is pinned to two digests anywhere in the tracked files (the
   helper containers of scripts carry a copy of a build.env value, and an
   image used only by scripts, such as tonistiigi/binfmt, is pinned in each
   script that runs it), or a copy differs from build.env.
4. An image that is pinned somewhere appears elsewhere with a tag but without
   a digest (outside comments and documentation): a script or workflow that
   runs it would pull whatever the tag points to that day.

Run from anywhere: python3 .github/scripts/check-image-digests.py. Needs git.
"""

import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
PINNED = re.compile(r"^(?P<name>[a-z0-9][a-z0-9._/-]*(?::[0-9]+)?(?:/[a-z0-9._-]+)*):(?P<tag>[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})@sha256:(?P<digest>[0-9a-f]{64})$")
# a pinned reference anywhere in a line
PINNED_IN_TEXT = re.compile(r"(?<![A-Za-z0-9_./:-])([a-z0-9][a-z0-9._/-]*:[A-Za-z0-9_][A-Za-z0-9_.-]*)@sha256:([0-9a-f]+)")

# files that name an image by its tag on purpose (rule 4 skips them)
NAMES_TAGS = {".github/upstream-watch.json"}

errors = []


def error(msg):
    errors.append(msg)


tracked = [r for r in subprocess.run(["git", "-C", str(ROOT), "ls-files", "-z"], capture_output=True, text=True, check=True).stdout.split("\0") if r]

# --- build.env -------------------------------------------------------------------
values = {}
for line in (ROOT / "build.env").read_text(encoding="utf-8").splitlines():
    m = re.match(r'^([A-Za-z_][A-Za-z0-9_]*)="?([^"]*)"?$', line)
    if m:
        values[m.group(1)] = m.group(2)
for k, v in values.items():
    if k.startswith("IMAGE_") and not PINNED.match(v):
        error(f"build.env: {k}={v} is not name:tag@sha256:<64 hex digits>")

# --- 1. FROM lines -------------------------------------------------------------
from_vars = set()
dockerfiles = [r for r in tracked if pathlib.PurePosixPath(r).name.startswith("Dockerfile")]
for rel in dockerfiles:
    lines = (ROOT / rel).read_text(encoding="utf-8").splitlines()
    global_args = set()
    stages = set()
    seen_from = False
    for n, line in enumerate(lines, 1):
        s = line.strip()
        m = re.match(r"^ARG\s+([A-Za-z_][A-Za-z0-9_]*)", s, re.I)
        if m and not seen_from:
            global_args.add(m.group(1))
        m = re.match(r"^FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?\s*$", s, re.I)
        if not m:
            if re.match(r"^FROM\s", s, re.I):
                error(f"{rel}:{n}: FROM line not understood: {s}")
            continue
        seen_from = True
        ref, stage = m.group(1), m.group(2)
        if stage:
            stages.add(stage.lower())
        if ref == "scratch" or ref.lower() in stages - ({stage.lower()} if stage else set()):
            continue
        v = re.fullmatch(r"\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)", ref)
        if not v:
            error(f"{rel}:{n}: FROM {ref}: name the base image by a build.env setting (ARG IMAGE_... before the first FROM, FROM ${{IMAGE_...}}); its value there is name:tag@sha256:<digest>")
            continue
        name = v.group(1) or v.group(2)
        if name not in values:
            error(f"{rel}:{n}: FROM {ref}: {name} is not a setting of build.env")
        elif name not in global_args:
            error(f"{rel}:{n}: FROM {ref}: declare ARG {name} before the first FROM")
        elif not PINNED.match(values[name]):
            error(f"{rel}:{n}: FROM {ref}: build.env gives {name}={values[name]}, not name:tag@sha256:<64 hex digits>")
        from_vars.add(name)

# --- 3. one digest per name:tag --------------------------------------------------
pins = {}  # name:tag -> {digest: [where]}
for k in sorted(from_vars | {k for k in values if k.startswith("IMAGE_")}):
    m = PINNED.match(values.get(k, ""))
    if m:
        pins.setdefault(f"{m['name']}:{m['tag']}", {}).setdefault(m["digest"], []).append(f"build.env {k}")
texts = {}
for rel in tracked:
    if rel == "build.env" or rel.endswith(".patch"):
        continue
    try:
        texts[rel] = (ROOT / rel).read_text(encoding="utf-8")
    except (UnicodeDecodeError, IsADirectoryError, FileNotFoundError):
        continue
for rel, text in texts.items():
    for n, line in enumerate(text.splitlines(), 1):
        for m in PINNED_IN_TEXT.finditer(line):
            ref, digest = m.group(1), m.group(2)
            if len(digest) != 64:
                # an abbreviated digest in prose (UPSTREAM.md) is checked by
                # check-settings.py against build.env
                if not rel.endswith(".md"):
                    error(f"{rel}:{n}: {ref}@sha256:{digest}: a digest has 64 hex digits")
                continue
            pins.setdefault(ref, {}).setdefault(digest, []).append(f"{rel}:{n}")
for ref, by_digest in sorted(pins.items()):
    if len(by_digest) > 1:
        where = "; ".join(f"sha256:{d[:12]}... in {', '.join(w)}" for d, w in sorted(by_digest.items()))
        error(f"{ref} is pinned to {len(by_digest)} digests: {where}. One image, one digest: take the value of build.env everywhere")

# --- 4. a pinned image without its digest ------------------------------------------
names = sorted({ref.rsplit(":", 1)[0] for ref in pins}, key=len, reverse=True)
if names:
    bare = re.compile(r"(?<![A-Za-z0-9_./:-])(" + "|".join(re.escape(x) for x in names) + r"):([A-Za-z0-9_][A-Za-z0-9_.-]*)(?![A-Za-z0-9_.@-])")
    for rel, text in texts.items():
        # documentation, and the watch list, which names the tags it follows
        if rel.endswith(".md") or rel in NAMES_TAGS:
            continue
        for n, line in enumerate(text.splitlines(), 1):
            if line.lstrip().startswith(("#", "//")):
                continue
            for m in bare.finditer(line):
                error(f"{rel}:{n}: {m.group(0)} without a digest; use the pinned name:tag@sha256:... (build.env, or the copy the other scripts carry)")

if errors:
    for e in errors:
        print("check-image-digests:", e, file=sys.stderr)
    sys.exit(1)
print(f"check-image-digests: {len(dockerfiles)} Dockerfiles, every FROM from build.env by digest; "
      f"{len(pins)} images pinned, one digest each")
