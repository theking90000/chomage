"""Select build inputs, compile each native image and assemble its OCI index."""

import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

from builds import ROOT, require, select_components
from oci import REGISTRY, manifest, output, run

APPLICATIONS = (ROOT / "applications.txt").read_text().strip().split("\n")
COMPONENTS = select_components(APPLICATIONS)
RELEASES = [image.application / "releases" / (name + ".yaml") for name, image in COMPONENTS.items()]

# All binaries compile intent, even when an optional controller isn't selected.
INTENT_PACKAGES = ["configuration/intent", "configuration/catalog", "applications/core/api",
                   "applications/networking/api", "applications/networking/plan",
                   "applications/editor/api", "applications/updater/api"]


def schema_sources():
    return [Path("applications") / owner / "crds" for owner in APPLICATIONS]


def schema_inputs():
    return ["applications/schemas.go", "distribution/schemas.go", "distribution/applications.txt",
            "distribution/components.json",
            *(f":(glob){source}/*.yaml" for source in schema_sources())]


def cli_paths():
    return ["Makefile", "go.mod", "go.sum", ".github/go-version", ".github/workflows/ci.yml",
            "configuration", "integrations", "infrastructure", "applications/core/definitions",
            *INTENT_PACKAGES, *schema_inputs(), *RELEASES,
            ":(exclude,glob)**/*_test.go", ":(exclude,glob)**/*.md"]


def image_paths(name):
    image = COMPONENTS[name]
    packages = [image.source, *INTENT_PACKAGES, *image.packages]
    return ["Makefile", "go.mod", "go.sum", ".github/builds.py", image.application / "build.py",
            *schema_inputs(), *(f":(glob){pkg}/*.go" for pkg in packages), ":(glob,exclude)**/*_test.go"]


def image_tag(name):
    # Hash the same tracked inputs that build() checks out for this binary.
    files = subprocess.check_output(["git", "ls-files", "-s", "-z", "--",
                                     ".github/go-version", ".github/images.py", COMPONENTS[name].packaging / "Dockerfile",
                                     *image_paths(name)])
    return "src-" + hashlib.sha256(files).hexdigest()


def build(arch):
    require(output("go", "env", "GOARCH") == arch, f"Expected a native {arch} runner")
    digests = {}
    for name in json.loads(os.environ["IMAGES"]):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp)
            files = subprocess.check_output(["git", "ls-files", "-z", "--", *image_paths(name)])
            run("git", "checkout-index", "--stdin", "-z", f"--prefix={src}/", input=files)
            run("make", name, cwd=src)
            metadata = src / "metadata.json"
            args = ["--build-arg", f"COMPONENT={name}"] if COMPONENTS[name].controller else []
            run("docker", "buildx", "build", "--platform", f"linux/{arch}", *args,
                "--file", COMPONENTS[name].packaging / "Dockerfile", "--metadata-file", metadata,
                "--label", "org.opencontainers.image.source=https://github.com/" + os.environ["GITHUB_REPOSITORY"],
                "--output", f"type=image,name={REGISTRY}/images/{name},push-by-digest=true,name-canonical=true,push=true",
                src / "bin")
            digests[name] = json.loads(metadata.read_text())["containerimage.digest"]
    with open(os.environ["GITHUB_OUTPUT"], "a") as f:
        print(f"{arch}={json.dumps(digests)}", file=f)


def assemble_images():
    for name in json.loads(os.environ["IMAGES"]):
        repo = f"{REGISTRY}/images/{name}"
        sources = []
        for arch in ("amd64", "arm64"):
            digest = json.loads(os.environ[arch.upper()])[name]
            require(re.fullmatch(r"sha256:[0-9a-f]{64}", digest), f"Invalid {name} {arch} digest")
            sources.append(f"{repo}@{digest}")
        run("docker", "buildx", "imagetools", "create", "--tag", f"{repo}:{image_tag(name)}", *sources)


def verify_image(name, ref):
    digest, index = manifest(f"{REGISTRY}/images/{name}{ref}")
    platforms = [item["platform"] for item in index["manifests"] if "platform" in item]
    require({"amd64", "arm64"} <= {p["architecture"] for p in platforms if p["os"] == "linux"},
            f"Missing Linux architecture for {name}")
    return digest
