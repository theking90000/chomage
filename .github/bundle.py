"""Assemble selected definitions and verify HelmReleases with pinned OCI artifacts."""

import hashlib
import json
import re
import shutil
import subprocess

from builds import ROOT, require
from images import COMPONENTS, RELEASES, image_tag, schema_sources
from oci import REGISTRY, check_version, manifest, output, run, summary

CHARTS = {}
for image in COMPONENTS.values():
    path = image.packaging / "chart"
    require(CHARTS.setdefault(image.chart, path) == path, f"Conflicting charts for {image.chart}")


def chart_version(name):
    tree = output("git", "rev-parse", f"HEAD:{CHARTS[name]}")
    return "0.0.0-h" + tree


def assemble_bundle(bundle):
    components = bundle / "components"
    components.mkdir(parents=True)
    for path in RELEASES:
        require(path.is_file() and not path.is_symlink(), f"Expected a regular component file: {path}")
        shutil.copyfile(path, components / path.name)
    target = bundle / "crds"
    target.mkdir()
    for source in schema_sources():
        definitions = sorted(source.glob("*.yaml"))
        require(definitions, f"Missing API definitions in {source}")
        for path in definitions:
            require(path.is_file() and not path.is_symlink(), f"Expected a regular CRD file: {path}")
            name = output("yq", "eval", "-N", ".metadata.name", path)
            require(re.fullmatch(r"[a-z][a-z0-9-]*(?:[.][a-z0-9-]+)+", name),
                    f"Expected one named CRD in {path}")
            destination = target / (name + ".yaml")
            require(not destination.exists(), f"Duplicate CRD name: {name}")
            shutil.copyfile(path, destination)


def inputs():
    parts = [check_version((ROOT / "VERSION").read_text().strip())]
    parts.extend(output("git", "rev-parse", f"HEAD:{path}") for path in RELEASES)
    parts.extend(image_tag(name) for name in COMPONENTS)
    parts.extend(chart_version(name) for name in CHARTS)
    return hashlib.sha256("\n".join(parts).encode()).hexdigest()


def chart(name, work):
    version = chart_version(name)
    repo = f"{REGISTRY}/charts/{name}"
    ref = f"{repo}:{version}"
    digest, descriptor = manifest(ref, optional=True)
    filename = f"{name}-{version}.tgz"
    status = "reused"
    if not digest:
        status = "published"
        run("helm", "package", CHARTS[name], "--version", version, "-d", work)
        run("helm", "push", work / filename, f"oci://{REGISTRY}/charts")
        digest, descriptor = manifest(ref)
    # Render the actual registry artifact, including on a cache hit.
    target = work / "verified"
    target.mkdir(exist_ok=True)
    run("helm", "pull", f"oci://{repo}", "--version", version, "-d", target)
    archive = target / filename
    layer = "sha256:" + hashlib.sha256(archive.read_bytes()).hexdigest()
    require(any(item["digest"] == layer and item["mediaType"] == "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
                for item in descriptor["layers"]), f"Unexpected chart content for {name}")
    if status == "published":
        require(archive.read_bytes() == (work / filename).read_bytes(), f"Chart upload mismatch for {name}")
    summary(f"| {name} chart | {status} | `{digest}` |")
    return digest, archive


def render(bundle, pins, archives):
    """Use the same substitutions as bootstrap with representative namespace names."""
    for name in COMPONENTS:
        path = bundle / "components" / (name + ".yaml")
        text = path.read_text()
        for key, pin in pins.items():
            text = text.replace(f"__{key}_DIGEST__", pin)
        require("_DIGEST__" not in text, f"Unresolved digest in {path}")
        path.write_text(text)
        release = json.loads(output("yq", "-o=json", ".", path))
        spec = release["spec"]
        package = COMPONENTS[name].chart
        source = spec["chart"]
        require(source["kind"] == "OCIRepository" and source["spec"]["ref"]["digest"] == pins[package.upper() + "_CHART"] and
                source["spec"]["url"] == "oci://${registry}/charts/" + package, f"Wrong source for {name}")
        values = json.dumps(spec.get("values", {}))
        values = values.replace("${registry}", REGISTRY).replace("${workloadNamespace}", "chomage-apps")
        values = values.replace("${binding}", "chomage-sync/chomage")
        require("${" not in values, f"Unresolved template variable for {name}")
        image = json.loads(values)["image"]
        require(image["repository"] == f"{REGISTRY}/images/{name}" and
                image["digest"] == pins[name.upper() + "_IMAGE"], f"Wrong image for {name}")
        run("helm", "lint", CHARTS[package], "-f", "-", input=values, text=True)
        rendered = run("helm", "template", spec["releaseName"], archives[package],
                       "--namespace", release["metadata"]["namespace"], "-f", "-",
                       input=values, stdout=subprocess.PIPE, text=True).stdout
        require(rendered.strip(), f"Empty Helm render for {name}")
        print(f"::group::Rendered {name}\n{rendered}\n::endgroup::")
