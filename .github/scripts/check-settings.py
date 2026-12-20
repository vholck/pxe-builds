#!/usr/bin/env python3
"""Check that build.env is the only place that gives a build setting a value.

README.md ("Building"): build.env is the only file that sets a build setting;
nothing else carries a default of its own. This fails when:

1. build.env has a line that sh, docker compose and this script could read
   differently (only NAME=value, NAME="value with spaces" and comments), or
   a name twice.
2. A tracked file other than build.env gives a build.env setting a fallback:
   ${NAME:-x}, ${NAME-x}, ${NAME:=x} or ${NAME=x} (scripts, compose files,
   workflows, docs), or a Dockerfile declares ARG NAME=x.
3. The lists of an image disagree. Each firmware image names its settings in
   two places that Docker needs anyway: the ARGs of its Dockerfile (image
   build) and the require_settings call of its build script (run time); CI
   passes exactly those (build-info/settings.sh). The coreos image does the
   same with Dockerfile.stage and assemble.sh. Checked: the build script
   requires every setting it reads and nothing that is not in build.env; the
   compose file lists exactly the same names, by name only; a setting a
   Dockerfile RUN step uses is declared as ARG; every setting of build.env is
   read by some image.
4. A patch gives a build setting a default that differs from build.env:
   Kconfig "default", "#define NAME value" and EDK2 "DEFINE NAME = value"
   in the lines a patch adds. The build always passes the build.env value;
   the default only lets the patched source build on its own.
5. The "Pinned versions" table of UPSTREAM.md names a version for a setting
   of build.env (the tag or commit at the start of its "Pinned at" cell)
   that is not the setting's value (a commit, and the digest of a base
   image as name:tag@sha256:<12 or more hex digits>, may be abbreviated).

Run from anywhere: python3 .github/scripts/check-settings.py. Needs git, sh
and docker compose (for the compose files; "config" needs no daemon).
"""

import json
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
BUILD_ENV = ROOT / "build.env"

# Images that read build.env: their Dockerfile, the build script whose
# require_settings call lists the run-time settings, and the compose file of
# local builds (None: built with docker build only).
IMAGES = {
    "ipxe-build": ("ipxe-build/Dockerfile", "ipxe-build/build-ipxe.sh", None),
    "rpi-uboot-build": ("rpi-uboot-build/Dockerfile", "rpi-uboot-build/build.sh", "rpi-uboot-build/docker-compose.yml"),
    "rpi-uefi-build": ("rpi-uefi-build/Dockerfile", "rpi-uefi-build/build.sh", "rpi-uefi-build/docker-compose.yml"),
    # the stage image's Dockerfile and assemble.sh, which records the settings
    # and puts them into the image tag
    "coreos-build": ("coreos-build/Dockerfile.stage", "coreos-build/assemble.sh", None),
}

errors = []


def error(msg):
    errors.append(msg)


# --- 1. build.env ---------------------------------------------------------------
PLAIN = re.compile(r"^([A-Za-z_][A-Za-z0-9_]*)=([A-Za-z0-9_./:,+@%-]*)$")
QUOTED = re.compile(r'^([A-Za-z_][A-Za-z0-9_]*)="([^"$`\\]*)"$')
values = {}
for n, line in enumerate(BUILD_ENV.read_text(encoding="utf-8").splitlines(), 1):
    if not line.strip() or line.startswith("#"):
        continue
    m = PLAIN.match(line) or QUOTED.match(line)
    if not m:
        error(f"build.env:{n}: not a plain NAME=value line (allowed: letters, digits and _./:,+@%- , or a double-quoted value without $, ` or \\): {line}")
        continue
    if m.group(1) in values:
        error(f"build.env:{n}: {m.group(1)} is set twice")
    values[m.group(1)] = m.group(2)
keys = set(values)

# --- 2. no second default ------------------------------------------------------
tracked = subprocess.run(["git", "-C", str(ROOT), "ls-files", "-z"], capture_output=True, text=True, check=True).stdout.split("\0")
key_alt = "|".join(sorted(keys, key=len, reverse=True))
FALLBACK = re.compile(r"\$\{(" + key_alt + r")(:?[-=])")
ARG_DEFAULT = re.compile(r"^\s*ARG\s+(" + key_alt + r")\s*=")
for rel in tracked:
    if not rel or rel == "build.env" or rel.endswith(".patch"):
        continue
    path = ROOT / rel
    try:
        text = path.read_text(encoding="utf-8")
    except (UnicodeDecodeError, IsADirectoryError, FileNotFoundError):
        continue
    for n, line in enumerate(text.splitlines(), 1):
        for m in FALLBACK.finditer(line):
            error(f"{rel}:{n}: ${{{m.group(1)}{m.group(2)}...}} gives the build.env setting {m.group(1)} a second value; take it from build.env")
        m = ARG_DEFAULT.match(line)
        if m and "Dockerfile" in path.name:
            error(f"{rel}:{n}: ARG {m.group(1)}= gives the build.env setting a default; declare it without a value")


# --- 3. the lists of each image -----------------------------------------------
def helper(func, *args):
    out = subprocess.run(["sh", "-c", f'. build-info/settings.sh; {func} "$@"', "sh", *args],
                         cwd=ROOT, capture_output=True, text=True, check=True).stdout
    return [x for x in out.split() if x]


def referenced(text):
    found = set()
    for line in text.splitlines():
        if line.lstrip().startswith("#"):
            continue
        found |= set(re.findall(r"\$\{?(" + key_alt + r")\b", line))
    return found


used = set()
for image, (dockerfile, script, compose) in IMAGES.items():
    args = helper("settings_args", dockerfile)
    required = helper("settings_required", script)
    used |= set(args) | set(required)
    if not required:
        error(f"{script}: no require_settings call at the start of a line")
    for name in required:
        if name not in keys:
            error(f"{script}: require_settings names {name}, which build.env does not set")
    for name in sorted(referenced((ROOT / script).read_text(encoding="utf-8")) - set(required)):
        error(f"{script}: reads {name} from build.env but does not list it in require_settings, so CI does not pass it")
    df_text = (ROOT / dockerfile).read_text(encoding="utf-8")
    run_refs = set()
    for block in re.split(r"\n(?=[A-Z]+\s)", df_text):
        if block.startswith("RUN"):
            run_refs |= referenced(block)
    for name in sorted(run_refs - set(args)):
        error(f"{dockerfile}: a RUN step uses {name} but the Dockerfile does not declare ARG {name}")
    if compose:
        # Names: the environment as written (--no-interpolate keeps a name
        # given without a value), the build args as compose resolves them with
        # build.env (it leaves out an arg given by name only when it has no value)
        lists = {}
        for kind, before, after in (("environment", [], ["--no-interpolate"]), ("build args", ["--env-file", str(BUILD_ENV)], [])):
            out = subprocess.run(["docker", "compose", "-f", str(ROOT / compose), *before, "config", *after, "--format", "json"],
                                 capture_output=True, text=True)
            if out.returncode:
                error(f"{compose}: docker compose config failed: {out.stderr.strip()}")
                break
            svc = next(iter(json.loads(out.stdout)["services"].values()))
            entries = svc.get("environment") if kind == "environment" else (svc.get("build") or {}).get("args")
            if isinstance(entries, dict):
                names = set(entries)
            else:
                names = {e.split("=", 1)[0] for e in entries or []}
            lists[kind] = names & keys
        else:
            for kind, want in (("environment", required), ("build args", args)):
                if lists[kind] != set(want):
                    error(f"{compose}: {kind} list the build.env settings {sorted(lists[kind])}, but the image takes {sorted(want)}")
        # A setting is given by name only: "- NAME", never "NAME: value" or "- NAME=value"
        for n, line in enumerate((ROOT / compose).read_text(encoding="utf-8").splitlines(), 1):
            m = re.match(r"^\s*(?:-\s*)?(" + key_alt + r")\s*[:=]\s*\S", line)
            if m:
                error(f"{compose}:{n}: {m.group(1)} has a value of its own; list it by name only, compose takes it from --env-file ../build.env")
# The other images take build settings only as Dockerfile ARGs (their base
# image); CI passes exactly those (settings_args)
for rel in tracked:
    if rel and pathlib.PurePosixPath(rel).name.startswith("Dockerfile"):
        used |= set(helper("settings_args", rel))
for name in sorted(keys - used):
    error(f"build.env: {name} is read by no image (no Dockerfile ARG, no require_settings)")

# --- 4. defaults inside patches ------------------------------------------------
FAN_MODES = {"firmware": "0", "on": "1", "ramp": "2"}


def expected(kind, name):
    """The default a patch should have for NAME, or None when NAME is not a setting."""
    fan = values.get("RPI5_FAN")
    if kind == "kconfig" and name == "RPI5_FAN" and fan:
        return "y" if fan in ("ramp", "on") else "n"
    if kind == "kconfig" and name == "RPI5_FAN_RAMP" and fan:
        return "y" if fan == "ramp" else "n"
    if name == "RPI5_FAN_MODE" and fan in FAN_MODES:
        return FAN_MODES[fan] if kind == "DEFINE" else "FAN_MODE_" + fan.upper()
    return values.get(name)


checked = 0
for rel in tracked:
    if not rel.endswith(".patch"):
        continue
    config = None
    for n, line in enumerate((ROOT / rel).read_text(encoding="utf-8", errors="replace").splitlines(), 1):
        if not line.startswith("+") or line.startswith("+++"):
            config = None if not line.startswith("+") else config
            continue
        body = line[1:]
        found = []
        m = re.match(r"^config\s+(\w+)\s*$", body)
        if m:
            config = m.group(1)
            continue
        m = re.match(r"^\s+default\s+(\S+)\s*$", body)
        if m and config:
            found.append(("kconfig", config, m.group(1)))
        m = re.match(r"^\s*#\s*define\s+(\w+)\s+(\S+)", body)
        if m:
            found.append(("define", m.group(1), m.group(2)))
        m = re.match(r"^\s*DEFINE\s+(\w+)\s*=\s*(\S+)", body)
        if m:
            found.append(("DEFINE", m.group(1), m.group(2)))
        for kind, name, got in found:
            want = expected(kind, name)
            if want is None:
                continue
            checked += 1
            if got != want:
                error(f"{rel}:{n}: default of {name} is {got}, build.env says {want}; change the patch's default with build.env")

# --- 5. the pin table of UPSTREAM.md -------------------------------------------
pins_checked = 0
section = None
for n, line in enumerate((ROOT / "UPSTREAM.md").read_text(encoding="utf-8").splitlines(), 1):
    if line.startswith("## "):
        section = line[3:].strip()
        continue
    if section != "Pinned versions" or not line.startswith("| ") or line.startswith("|---"):
        continue
    cells = [c.strip() for c in line.strip().strip("|").split("|")]
    if len(cells) < 3:
        continue
    named = [k for k in re.findall(r"`([A-Z][A-Z0-9_]*)`", cells[2]) if k in keys]
    if not named:
        continue
    lead = re.split(r"\(|\. ", cells[1], maxsplit=1)[0]
    tokens = re.findall(r"`([^`]+)`", lead)
    if not tokens:
        error(f"UPSTREAM.md:{n}: the pin of {', '.join(named)} names no tag or commit in backticks at the start of its cell")
    for t in tokens:
        pins_checked += 1
        # a commit may be abbreviated (7+ hex digits), and so may the digest
        # of an image (name:tag@sha256: and 12+ hex digits)
        ok = any(values[k] == t
                 or (re.fullmatch(r"[0-9a-f]{7,40}", t) and values[k].startswith(t))
                 or (re.fullmatch(r"[^@\s]+@sha256:[0-9a-f]{12,64}", t) and values[k].startswith(t))
                 for k in named)
        if not ok:
            error(f"UPSTREAM.md:{n}: `{t}` is not the value of {', '.join(named)} in build.env ({', '.join(values[k] for k in named)})")

if errors:
    for e in errors:
        print("check-settings:", e, file=sys.stderr)
    sys.exit(1)
print(f"check-settings: {len(keys)} settings in build.env, no second default; image lists agree; "
      f"{checked} patch defaults and {pins_checked} pins in UPSTREAM.md match build.env")
