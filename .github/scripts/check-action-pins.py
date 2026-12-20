#!/usr/bin/env python3
"""Fails when a workflow uses an action that is not pinned by commit SHA.

A tag such as actions/checkout@v6 can be moved by the action's owner to any
commit, and the workflows run actions with the registry token and deploy
keys. So every action from another repository is named by the full commit
SHA of a release, with that release in a comment:

    uses: actions/checkout@d23441a48e516b6c34aea4fa41551a30e30af803 # v6.1.0

Checked in every tracked .github/workflows/*.yml|yaml and
.github/actions/**/action.yml|yaml (composite actions):

- a `uses:` of another repository's action or reusable workflow
  (owner/repo[/path]@ref) has a 40-hex SHA and a `# v...` comment after it;
- a `docker://` image has a sha256 digest;
- one action (owner/repo) has one SHA and one version in all files;
- when the repository has .github/upstream-watch.json, each action's
  repository has a github-releases or github-tags entry there, so a new
  release is reported.

Local actions (./...) are not checked. A bump: take the new release's commit
(git ls-remote --tags https://github.com/<owner>/<repo> <tag>, the ^{} line
for an annotated tag) and change every line of that action together.
Run from the repository root; --self-test checks the matching. Exits 1 and
lists every line that breaks a rule.
"""
import json
import pathlib
import re
import subprocess
import sys

USES = re.compile(r"^\s*(?:-\s+)?uses:\s*(?P<q>['\"]?)(?P<ref>[^\s'\"#]+)(?P=q)(?P<rest>.*)$")
PINNED = re.compile(r"^(?P<action>[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)(?:/[^@\s]*)?@(?P<sha>[0-9a-f]{40})$")
VERSION = re.compile(r"^\s+#\s*(?P<version>v[0-9][^\s]*)")
DIGEST = re.compile(r"^docker://[^\s@]+@sha256:[0-9a-f]{64}$")
WATCH = ".github/upstream-watch.json"


def check_line(line):
    """None when the line is no external uses:, else (action, sha, version, problem)."""
    m = USES.match(line)
    if not m:
        return None
    ref, rest = m.group("ref"), m.group("rest")
    if ref.startswith("./"):
        return None
    if ref.startswith("docker://"):
        return (None, None, None, None if DIGEST.match(ref) else f"{ref}: a docker:// image needs a sha256 digest")
    p = PINNED.match(ref)
    if not p:
        return (None, None, None, f"{ref}: not pinned by a full commit SHA (owner/repo@<40 hex> # vX.Y.Z)")
    v = VERSION.match(rest)
    if not v:
        return (p.group("action"), p.group("sha"), None,
                f"{ref}: the SHA needs the release it is in a comment after it (# vX.Y.Z)")
    return (p.group("action"), p.group("sha"), v.group("version"), None)


def self_test():
    sha = "d23441a48e516b6c34aea4fa41551a30e30af803"
    cases = {
        f"      - uses: actions/checkout@{sha} # v6.1.0": ("actions/checkout", sha, "v6.1.0", None),
        f"        uses: docker/login-action@{sha}  #  v4.8.0": ("docker/login-action", sha, "v4.8.0", None),
        f"    uses: 'actions/setup-node@{sha}' # v4.4.0": ("actions/setup-node", sha, "v4.4.0", None),
        f"    uses: owner/repo/.github/workflows/x.yml@{sha} # v1.2.3": ("owner/repo", sha, "v1.2.3", None),
        "      - uses: ./.github/actions/inputs-built": None,
        "      - name: uses: in a name is no step": None,
        "        run: echo uses: actions/checkout@v6": None,
        "# uses: actions/checkout@v6": None,
        "docker://alpine@sha256:" + "0" * 64: None,
        "  uses: docker://alpine@sha256:" + "0" * 64: (None, None, None, None),
    }
    refused = [
        "      - uses: actions/checkout@v6",
        "      - uses: actions/checkout@v6.1.0 # v6.1.0",
        "      - uses: actions/checkout@main",
        f"      - uses: actions/checkout@{sha[:12]} # v6.1.0",
        f"      - uses: actions/checkout@{sha.upper()} # v6.1.0",
        f"      - uses: actions/checkout@{sha}",
        f"      - uses: actions/checkout@{sha} # six",
        f"      - uses: actions/checkout@{sha}# v6.1.0",
        "      - uses: docker://alpine:3.24",
    ]
    bad = 0
    for line, want in cases.items():
        got = check_line(line)
        if got != want:
            print(f"self-test: {line!r}: got {got}, expected {want}", file=sys.stderr)
            bad = 1
    for line in refused:
        got = check_line(line)
        if not got or not got[3]:
            print(f"self-test: {line!r} passed, should be refused", file=sys.stderr)
            bad = 1
    if not bad:
        print(f"self-test: {len(cases)} lines read and {len(refused)} refused as expected")
    return bad


def workflow_files():
    out = subprocess.run(["git", "ls-files", "-z", ".github"], capture_output=True, check=True).stdout
    for name in out.decode().split("\0"):
        if re.fullmatch(r"\.github/workflows/[^/]+\.ya?ml", name) or re.fullmatch(r"\.github/actions/.+/action\.ya?ml", name):
            yield name


def main():
    if sys.argv[1:] == ["--self-test"]:
        return self_test()
    problems = []
    seen = {}  # action -> {(sha, version): first place}
    count = 0
    for name in workflow_files():
        for number, line in enumerate(pathlib.Path(name).read_text(encoding="utf-8").splitlines(), 1):
            got = check_line(line)
            if not got:
                continue
            count += 1
            action, sha, version, problem = got
            if problem:
                problems.append(f"{name}:{number}: {problem}")
            if action and sha:
                seen.setdefault(action, {}).setdefault((sha, version), f"{name}:{number}")
    for action, pins in sorted(seen.items()):
        if len(pins) > 1:
            listed = ", ".join(f"{s[:12]} {v} ({where})" for (s, v), where in pins.items())
            problems.append(f"{action}: pinned to more than one commit or version: {listed}; change them together")
    watch = pathlib.Path(WATCH)
    if watch.is_file():
        entries = json.loads(watch.read_text(encoding="utf-8"))["watch"]
        watched = {e.get("repo") for e in entries if e.get("type") in ("github-releases", "github-tags")}
        for action in sorted(seen):
            if action not in watched:
                problems.append(f"{action}: no github-releases entry in {WATCH}, so a new release would not be reported")
    for p in problems:
        print(f"Error: {p}", file=sys.stderr)
    if problems:
        return 1
    print(f"Actions: {count} external uses, {len(seen)} actions, each pinned by one commit SHA with its version"
          + (f"; each watched in {WATCH}" if watch.is_file() else ""))
    return 0


if __name__ == "__main__":
    sys.exit(main())
