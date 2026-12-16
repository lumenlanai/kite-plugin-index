"""Permit a bootstrap without a previous directory only for the oldest tag."""

import os
import re
import subprocess


def precedence(tag):
    match = re.fullmatch(
        r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)"
        r"(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?"
        r"(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?",
        tag,
    )
    if not match:
        return None
    prerelease = match[4]
    identifiers = tuple(
        (0, int(part)) if part.isdigit() else (1, part)
        for part in prerelease.split(".")
    ) if prerelease else ()
    return (*map(int, match.groups()[:3]), prerelease is None, identifiers)


current = os.environ["GITHUB_REF_NAME"]
tags = subprocess.check_output(["git", "tag", "--list", "v*"], text=True).splitlines()
if current not in tags:
    raise SystemExit("Current release tag is missing from the checkout.")

current_version = precedence(current)
for tag in tags:
    if tag == current:
        continue
    other_version = precedence(tag)
    if current_version is None or other_version is None or other_version <= current_version:
        raise SystemExit(f"Previous directory unavailable and {tag} prevents a first release.")
