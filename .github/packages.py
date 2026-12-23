"""Plan, build and verify releases of independently installed Applications."""

import argparse
from dataclasses import dataclass
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile

import yaml


NAME = re.compile(r"[a-z][a-z0-9]*(?:-[a-z0-9]+)*")
VERSION = re.compile(r"(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}(?:-[a-zA-Z0-9.-]+)?")
SHARED = {".github/packages.py", ".github/oci.py", ".github/workflows/charts.yml",
          ".github/workflows/package.yml"}


@dataclass(frozen=True)
class Package:
    directory: Path
    name: str
    version: str
    manual: bool
    images: dict

    def image(self, registry, key):
        return f"{registry}/images/{self.name}" + ("" if key == "image" else "/" + key)


def require(ok, message):
    if not ok:
        raise ValueError(message)


def unique(pairs):
    result = dict(pairs)
    require(len(pairs) == len(result), "Duplicate release field or image name")
    return result


def regular_tree(root):
    require(root.is_dir() and not root.is_symlink() and
            all(not p.is_symlink() and (p.is_dir() or p.is_file()) for p in root.rglob("*")),
            f"Expected a regular directory without links: {root}")


def package(directory):
    regular_tree(directory)
    release = json.loads((directory / "release.json").read_bytes(), object_pairs_hook=unique)
    require(isinstance(release, dict) and release.keys() <= {"manualOnly", "images"},
            f"Invalid release options in {directory}")
    manual, images = release.get("manualOnly", False), release.get("images", {})
    require(isinstance(manual, bool) and isinstance(images, dict), f"Invalid release in {directory}")
    chart = yaml.safe_load((directory / "chart/Chart.yaml").read_bytes())
    name, version = chart["name"], chart["version"]
    require(name == directory.name and NAME.fullmatch(name) and len(name) <= 48 and name != "all",
            f"Chart name must match its unique Application directory: {directory}")
    require(isinstance(version, str) and len(version) <= 128 and VERSION.fullmatch(version),
            f"Expected an exact Application version in {directory}")
    for key, file in images.items():
        require(NAME.fullmatch(key) and isinstance(file, str) and
                re.fullmatch(r"(?:[\w-][\w.-]*/)*[\w-][\w.-]*", file, re.ASCII) and
                (directory / file).is_file(), f"Invalid image or build file in {directory}")
    return Package(directory, name, version, manual, images)


def discover():
    # Keep platform chart and image repositories outside package control.
    reserved = set()
    for entry in json.loads(Path("distribution/components.json").read_bytes()):
        reserved.update([entry["application"], *entry["images"]])
    apps = {}
    for release in sorted(Path("applications").glob("*/release.json")):
        app = package(release.parent)
        require(app.name not in reserved and app.name not in apps,
                f"Duplicate or reserved destination: {app.name}")
        apps[app.name] = app
    return apps


def select(apps, requested="all", changes=None):
    if requested != "all":
        require(requested in apps and changes is None, "Select a known Application on manual dispatch")
        return [apps[requested]]
    return [app for app in apps.values() if not app.manual and (
        changes is None or SHARED.intersection(changes) or
        any(path.startswith(f"applications/{app.name}/") for path in changes))]


def plan():
    before = os.environ.get("BEFORE")
    changes = None
    if os.environ["GITHUB_REF"] == "refs/heads/main" and before and before != "0" * 40:
        changes = subprocess.check_output(["git", "diff", "--name-only", "-z", "--no-renames",
                                           before, "HEAD"]).decode().split("\0")
    selected = select(discover(), os.environ.get("CHART") or "all", changes)
    matrix = [{"name": app.name, "images": bool(app.images)} for app in selected]
    print(json.dumps(matrix))
    with open(os.environ["GITHUB_OUTPUT"], "a") as out:
        print("packages=" + json.dumps(matrix), file=out)
