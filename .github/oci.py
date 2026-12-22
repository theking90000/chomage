"""Inspect and verify the OCI artifacts used by the platform build."""

import hashlib
import json
import os
import re
import subprocess
import sys

from builds import require

REGISTRY = "ghcr.io/" + os.environ["GITHUB_REPOSITORY"].lower()
REPO = REGISTRY + "/releases/chomage"
COMMIT = os.environ["GITHUB_SHA"]
VERSION = "org.opencontainers.image.version"
INPUTS = "dev.chomage.inputs"


def run(*args, **kwargs):
    return subprocess.run(args, check=True, **kwargs)


def output(*args):
    return subprocess.check_output(args, text=True).strip()


def summary(line):
    print(line, flush=True)
    with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as f:
        print(line, file=f)


def check_version(version):
    require(re.fullmatch(r"(?:0|[1-9]\d*)(?:\.(?:0|[1-9]\d*)){2}", version, re.ASCII),
            "Expected an exact X.Y.Z version")
    return version


def manifest(ref, optional=False):
    """Only a confirmed missing tag is a cache miss. Preserve the registry bytes."""
    result = subprocess.run(["docker", "buildx", "imagetools", "inspect", ref, "--raw"],
                            capture_output=True)
    if result.returncode:
        error = result.stderr.decode().strip()
        if optional and error.endswith(f"{ref}: not found"):
            return None, {}
        sys.exit(error or f"Could not inspect {ref}")
    digest = "sha256:" + hashlib.sha256(result.stdout).hexdigest()
    if "@" in ref:
        require(ref.endswith("@" + digest), f"Digest mismatch for {ref}")
    return digest, json.loads(result.stdout)
