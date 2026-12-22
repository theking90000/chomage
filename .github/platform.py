"""Build the Chomage platform on main and promote an exact OCI bundle by digest."""

import json
import os
from pathlib import Path
import re
import sys
import tempfile

from builds import ROOT, require
from bundle import CHARTS, assemble_bundle, chart, inputs, render
from images import COMPONENTS, assemble_images, build, cli_paths, image_tag, verify_image
from oci import (COMMIT, INPUTS, REGISTRY, REPO, VERSION, check_version, manifest,
                 output, run, summary)


def verify_candidate(digest, descriptor, version):
    annotations = descriptor["annotations"]
    revision = annotations["org.opencontainers.image.revision"]
    require(re.fullmatch(r"main@sha1:[0-9a-f]{40}", revision) and annotations[VERSION] == version
            and annotations.get(INPUTS), "Select a main build for the requested version")
    commit = revision.split(":")[1]
    require(manifest(f"{REPO}:sha-{commit}")[0] == digest, "Commit tag does not match the candidate")
    summary(f"Candidate **{version}** from `{commit[:12]}` — `{digest}`")


def plan():
    before = os.environ["BEFORE"]
    cli = before == "0" * 40 or bool(output("git", "diff", "--name-only", before, "HEAD", "--", *cli_paths()))
    current_digest, current = manifest(f"{REPO}:main", optional=True)
    changed = current.get("annotations", {}).get(INPUTS) != inputs()
    builds = []
    summary("## Platform build plan\n")
    if changed:
        for name in COMPONENTS:
            tag = image_tag(name)
            digest, _ = manifest(f"{REGISTRY}/images/{name}:{tag}", optional=True)
            if not digest:
                builds.append(name)
            summary(f"- {name} image — " + (f"reuse `{digest}`" if digest else "build amd64 and arm64"))
    else:
        verify_candidate(current_digest, current, (ROOT / "VERSION").read_text().strip())
        summary("\nPlatform inputs unchanged. Reused all images, charts and the bundle.")
    with open(os.environ["GITHUB_OUTPUT"], "a") as f:
        print("cli=" + json.dumps(cli), file=f)
        print("platform=" + json.dumps(changed), file=f)
        print("images=" + json.dumps(builds), file=f)


def tag(digest, target):
    run("flux", "tag", "artifact", f"oci://{REPO}@{digest}", "--tag", target)
    actual, _ = manifest(f"{REPO}:{target}")
    require(actual == digest, f"Failed to verify {target} after tagging")
    summary(f"\n**{target}** — `{REPO}@{digest}`")


def publish(work):
    assemble_images()
    version = check_version((ROOT / "VERSION").read_text().strip())
    summary(f"## Chomage {version} candidate\n\n| Component | Result | Digest |\n|---|---|---|")
    pins, archives = {}, {}
    for name in COMPONENTS:
        digest = verify_image(name, ":" + image_tag(name))
        pins[name.upper() + "_IMAGE"] = digest
        summary(f"| {name} image | verified amd64 + arm64 | `{digest}` |")
    for name in CHARTS:
        pins[name.upper() + "_CHART"], archives[name] = chart(name, work)

    bundle = work / "bundle"
    assemble_bundle(bundle)
    render(bundle, pins, archives)
    key = inputs()
    ref = f"{REPO}:sha-{COMMIT}"
    digest, _ = manifest(ref, optional=True)
    if not digest:
        pushed = json.loads(output(
            "flux", "push", "artifact", "oci://" + ref, "--path", bundle, "--reproducible",
            "--source", "https://github.com/" + os.environ["GITHUB_REPOSITORY"],
            "--revision", f"main@sha1:{COMMIT}", "--annotations", f"{VERSION}={version}",
            "--annotations", f"{INPUTS}={key}", "--output=json"))
        digest = pushed["digest"]
    actual, descriptor = manifest(ref)
    annotations = descriptor["annotations"]
    require(actual == digest and annotations[INPUTS] == key and annotations[VERSION] == version,
            "Commit tag does not match the selected inputs")
    verified = work / "verified-bundle"
    verified.mkdir()
    run("flux", "pull", "artifact", f"oci://{REPO}@{digest}", "--output", verified)
    run("diff", "-r", bundle, verified)
    summary("\nAll charts rendered. Bundle verified by digest.")
    # A queued run or a retry of an old commit must never roll main back.
    head = output("gh", "api", "repos/" + os.environ["GITHUB_REPOSITORY"] + "/commits/main", "--jq", ".sha")
    if head == COMMIT:
        tag(digest, "main")
    else:
        summary("A newer commit is on main. Leaving channel publication to its build.")


def promote():
    version = check_version(os.environ["VERSION"])
    digest = os.environ["BUNDLE"]
    require(re.fullmatch(r"sha256:[0-9a-f]{64}", digest), "Expected an exact bundle digest")
    _, descriptor = manifest(f"{REPO}@{digest}")
    verify_candidate(digest, descriptor, version)
    existing, _ = manifest(f"{REPO}:{version}", optional=True)
    if existing:
        require(existing == digest, f"Refusing to overwrite stable version {version}")
        summary(f"{version} already selects `{digest}`.")
        return
    tag(digest, version)


if __name__ == "__main__":
    if sys.argv[1] == "plan":
        plan()
    elif sys.argv[1] == "build":
        build(sys.argv[2])
    elif sys.argv[1] == "publish":
        os.environ["HELM_REGISTRY_CONFIG"] = str(Path.home() / ".docker/config.json")
        with tempfile.TemporaryDirectory() as work:
            publish(Path(work))
    elif sys.argv[1] == "promote":
        promote()
    else:
        sys.exit("Expected plan, build, publish or promote")
