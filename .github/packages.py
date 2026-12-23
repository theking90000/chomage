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
    require(len(pairs) == len(result), "Duplicate JSON field")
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


def run(*args, **kwargs):
    return subprocess.run(args, check=True, **kwargs)


def check(app):
    """Check one copied package without the parent module or workspace."""
    with tempfile.TemporaryDirectory() as tmp:
        directory = shutil.copytree(app.directory, Path(tmp) / app.name)
        env = {**os.environ, "GOWORK": "off"}
        if (directory / "go.mod").is_file():
            module = json.loads(subprocess.check_output(
                ["go", "mod", "edit", "-json"], cwd=directory, env=env))
            for replacement in module.get("Replace") or []:
                require(replacement["New"].get("Version"),
                        f"{app.name} must use released dependencies, remove local Go replacements")
            for command in ("build", "test"):
                run("go", command, "-mod=readonly", "-buildvcs=false", "./...", cwd=directory, env=env)
        if (directory / "chart-tests/check.py").is_file():
            run(sys.executable, "chart-tests/check.py", cwd=directory, env=env)


def build(app, work):
    """Build only from the selected Application's original inputs."""
    if not app.images:
        return
    context = files = app.directory
    stage = app.directory / "build_image.py"
    if stage.exists():
        context = work / "context"
        run(sys.executable, stage, "--stage-only", context)
        regular_tree(context)
        files = context / "applications" / app.name
    images = work / "images"
    images.mkdir()
    labels = []
    if "GITHUB_REPOSITORY" in os.environ:
        source = "https://github.com/" + os.environ["GITHUB_REPOSITORY"]
        labels = ["--label", "org.opencontainers.image.source=" + source]
    for key, file in app.images.items():
        run("docker", "buildx", "build", "--platform", "linux/amd64,linux/arm64",
            "--label", f"org.opencontainers.image.title={app.name}/{key}", *labels,
            "--provenance=false", "--build-arg", "SOURCE_DATE_EPOCH=0",
            "--output", f"type=oci,tar=false,rewrite-timestamp=true,dest={images / key}",
            "--file", files / file, context)


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def image_digest(layout, title):
    """Inspect an OCI layout as data, without executing or extracting an image."""
    regular_tree(layout)

    def blob(desc):
        pin = desc["digest"]
        require(re.fullmatch(r"sha256:[0-9a-f]{64}", pin) and not {"urls", "data"}.intersection(desc),
                f"Expected a local OCI blob in {layout}")
        path = layout / "blobs/sha256" / pin[7:]
        with path.open("rb") as stream:
            require(path.stat().st_size == desc["size"] and
                    hashlib.file_digest(stream, "sha256").hexdigest() == pin[7:],
                    f"Corrupt image blob in {layout}")
        return path

    def document(desc, kind):
        require(desc["mediaType"] == f"application/vnd.oci.image.{kind}.v1+json",
                f"Expected an OCI {kind} in {layout}")
        return json.loads(blob(desc).read_bytes(), object_pairs_hook=unique)

    root, = json.loads((layout / "index.json").read_bytes(), object_pairs_hook=unique)["manifests"]
    descriptors = document(root, "index")["manifests"]
    platforms = []
    for desc in descriptors:
        manifest = document(desc, "manifest")
        config = document(manifest["config"], "config")
        require(config["config"]["Labels"]["org.opencontainers.image.title"] == title,
                f"Expected image {title} in {layout}")
        for layer in manifest["layers"]:
            blob(layer)
        require(all(config[field] == desc["platform"][field] for field in ("os", "architecture")),
                f"Image architecture mismatch in {layout}")
        platforms.append((config["os"], config["architecture"]))
    require(sorted(platforms) == [("linux", "amd64"), ("linux", "arm64")],
            f"Missing or duplicate platform in {layout}")
    return root["digest"]


def container_images(value):
    if isinstance(value, dict):
        for key, child in value.items():
            if key in ("containers", "initContainers") and isinstance(child, list):
                for container in child:
                    if isinstance(container, dict) and isinstance(container.get("image"), str):
                        yield container["image"]
            else:
                yield from container_images(child)
    elif isinstance(value, list):
        for child in value:
            yield from container_images(child)


def assemble(app, registry, work):
    chart = work / "chart"
    shutil.copytree(app.directory / "chart", chart)
    pins = {}
    for key in app.images:
        repo = app.image(registry, key)
        pin = image_digest(work / "images" / key, f"{app.name}/{key}")
        pins[repo] = pin
        run("yq", "-i", '.[strenv(KEY)].repository = strenv(REPO) | .[strenv(KEY)].digest = strenv(PIN)',
            chart / "values.yaml", env={**os.environ, "KEY": key, "REPO": repo, "PIN": pin})
    run("helm", "package", chart, "-d", work)
    archive = work / f"{app.name}-{app.version}.tgz"
    metadata = yaml.safe_load(subprocess.check_output(["helm", "show", "chart", archive]))
    require((metadata["name"], metadata["version"]) == (app.name, app.version),
            "Packaged chart identity differs from the selected Application")
    run("helm", "lint", "--strict", archive)
    rendered = subprocess.check_output(["helm", "template", app.name, archive, "--include-crds"])
    require(rendered.strip(), f"Empty chart for {app.name}")
    images = set(container_images(list(yaml.safe_load_all(rendered))))
    for repo, pin in pins.items():
        actual = {image for image in images if image == repo or image.startswith((repo + "@", repo + ":"))}
        require(actual == {repo + "@" + pin},
                f"Expected the exact image pin in the rendered chart: {repo}@{pin}")
    return archive, pins


def contents(archive, name):
    """Helm writes current timestamps on every package. Compare the files on retries."""
    files = {}
    with tarfile.open(archive, "r:gz") as chart:
        for member in chart:
            path = Path(member.name)
            require(member.isfile() and path.is_relative_to(name) and ".." not in path.parts
                    and str(path) == member.name and "\\" not in member.name and path not in files,
                    f"Unexpected member in {archive.name}")
            files[path] = digest(chart.extractfile(member).read())
    return files


def verify_chart(app, repo, descriptor, archive, fresh):
    with tempfile.TemporaryDirectory() as work:
        run("helm", "pull", "oci://" + repo, "--version", app.version, "-d", work)
        pulled = Path(work) / archive.name
        layer, = descriptor["layers"]
        require(layer["mediaType"] == "application/vnd.cncf.helm.chart.content.v1.tar+gzip" and
                layer["digest"] == digest(pulled.read_bytes()), f"Unverified chart layer for {repo}")
        require(pulled.read_bytes() == archive.read_bytes() if fresh else
                contents(pulled, app.name) == contents(archive, app.name),
                f"{repo}:{app.version} has different contents. Choose a new chart version.")


def publish(app, registry, work, archive, pins):
    from oci import manifest, summary

    repo = f"{registry}/charts/{app.name}"
    ref = f"{repo}:{app.version}"
    contents(archive, app.name)
    chart_digest, descriptor = manifest(ref, optional=True)
    if chart_digest:
        verify_chart(app, repo, descriptor, archive, False)
    for key in app.images:
        image = app.image(registry, key)
        tag = f"{image}:{app.version}"
        current, _ = manifest(tag, optional=True)
        require(current is None or current == pins[image], f"Refusing to overwrite {tag}")
        if current is None:
            run("skopeo", "copy", "--all", "--preserve-digests",
                f"oci:{work / 'images' / key}", "docker://" + tag)
        with tempfile.TemporaryDirectory() as target:
            run("skopeo", "copy", "--all", "--preserve-digests", "docker://" + tag, "oci:" + target)
            require(image_digest(Path(target), f"{app.name}/{key}") == pins[image],
                    f"Image mismatch for {tag}")
        summary(f"- Image {tag} verified at " + pins[image])

    # The per-package publish job is serialized. Re-read before committing the release.
    current, descriptor = manifest(ref, optional=True)
    require(not chart_digest or chart_digest == current, f"Chart changed during verification: {ref}")
    if not chart_digest:
        if not current:
            run("helm", "push", archive, f"oci://{registry}/charts")
        chart_digest, descriptor = manifest(ref)
        verify_chart(app, repo, descriptor, archive, not current)
    summary(f"- Chart {ref} verified at {chart_digest}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    commands.add_parser("plan")
    commands.add_parser("check").add_argument("directory", type=Path)
    build_command = commands.add_parser("build")
    build_command.add_argument("directory", type=Path)
    build_command.add_argument("work", type=Path)
    build_command.add_argument("--registry", help="repository prefix to embed in an offline build")
    publish_command = commands.add_parser("publish")
    publish_command.add_argument("name")
    publish_command.add_argument("work", type=Path)
    args = parser.parse_args()
    if args.action == "plan":
        return plan()
    if args.action == "check":
        return check(package(args.directory.absolute()))
    if args.action == "build":
        app = package(args.directory.absolute())
        require(not args.work.resolve().is_relative_to(app.directory.resolve()),
                "Use a new output directory outside the Application")
        registry = args.registry or "ghcr.io/" + os.environ["GITHUB_REPOSITORY"].lower()
        args.work.mkdir()
        build(app, args.work)
        assemble(app, registry, args.work)
        return
    manual = os.environ["GITHUB_EVENT_NAME"] == "workflow_dispatch"
    require(manual or os.environ["GITHUB_EVENT_NAME"] == "push" and
            os.environ["GITHUB_REF"].startswith("refs/tags/v"), "No release authorization")
    requested = os.environ.get("CHART") if manual else "all"
    selected = select(discover(), requested or "all")
    app, = [app for app in selected if app.name == args.name]
    registry = "ghcr.io/" + os.environ["GITHUB_REPOSITORY"].lower()
    os.environ["HELM_REGISTRY_CONFIG"] = str(Path.home() / ".docker/config.json")
    args.work.mkdir(exist_ok=True)
    archive, pins = assemble(app, registry, args.work)
    publish(app, registry, args.work, archive, pins)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError, tarfile.TarError, yaml.YAMLError) as error:
        sys.exit(f"Application release failed: {error}")
