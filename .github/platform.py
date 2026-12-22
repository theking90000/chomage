"""Build the Chomage platform on main and promote an exact OCI bundle by digest."""

import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

ROOT = Path("distribution")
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


def require(ok, message):
    if not ok:
        sys.exit(message)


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


CONTROLLERS = {
    "operator": "applications/core/operator",
    "access": "applications/core/access",
    "network": "applications/networking/operator",
    "permission": "applications/editor/controller",
}


def select_components(owners):
    apps = json.loads((ROOT / "components.json").read_text())
    known = {app["application"] for app in apps}
    require(len(known) == len(apps) and all(re.fullmatch(r"[a-z][a-z0-9-]*", name) for name in known)
            and all(app["images"] for app in apps), "Invalid Application in distribution/components.json")
    require(owners == sorted(set(owners)),
            "Expected a sorted list of unique Application names in distribution/applications.txt")
    require(set(owners) <= known, "Unknown distribution Application")
    images = []
    for app in apps:
        name = app["application"]
        if name not in owners:
            require(not app.get("required"), f"Distribution requires {name}")
            continue
        for dependency in app.get("requires", []):
            require(dependency in owners, f"{name} requires {dependency}")
        for image in app["images"]:
            require(re.fullmatch(r"[a-z][a-z0-9-]*", image) and image not in images,
                    f"Invalid or duplicate component {image}")
            images.append(image)
    return images


APPLICATIONS = (ROOT / "applications.txt").read_text().strip().split("\n")
COMPONENTS = select_components(APPLICATIONS)


def chart_name(name):
    return "operator" if name in CONTROLLERS else name


CHARTS = sorted({chart_name(name) for name in COMPONENTS})


def packaging(name):
    return ROOT / "operator" if name in CONTROLLERS else Path("applications") / name


# The CLI and every component currently compile configuration/intent.
INTENT_APIS = ["applications/core/api", "applications/networking/api",
               "applications/editor/api", "applications/updater/api"]
RELEASE_PACKAGES = ["integrations/flux/release", "integrations/flux/resources",
                    "integrations/flux/source", "integrations/kubernetes"]
PACKAGES = {
    "editor": ["configuration/editor", "integrations/gitaccess"],
    **{name: ["integrations/kubernetes/controller", "integrations/flux/source"]
       for name in CONTROLLERS if name != "access"},
    "access": ["integrations/kubernetes/controller", "integrations/flux/resources", "integrations/flux/source", "integrations/kubernetes"],
    "updater": ["configuration/editor", *RELEASE_PACKAGES],
}


def schema_inputs():
    return ["applications/schemas.go", "distribution/schemas.go", "distribution/applications.txt",
            "distribution/components.json",
            *(f":(glob){source}/*.yaml" for source in schema_sources())]


def image_paths(name):
    packages = [CONTROLLERS.get(name, "applications/" + name), "configuration/intent",
                "configuration/catalog", *INTENT_APIS, *PACKAGES[name]]
    return ["Makefile", "go.mod", "go.sum", *schema_inputs(),
            *(f":(glob){pkg}/*.go" for pkg in packages), ":(glob,exclude)**/*_test.go"]


def image_tag(name):
    # Hash the same tracked inputs that build() checks out for this binary.
    files = subprocess.check_output(["git", "ls-files", "-s", "-z", "--",
                                     ".github/go-version", packaging(name) / "Dockerfile",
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
            args = ["--build-arg", f"COMPONENT={name}"] if name in CONTROLLERS else []
            run("docker", "buildx", "build", "--platform", f"linux/{arch}", *args,
                "--file", packaging(name) / "Dockerfile", "--metadata-file", metadata,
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


def chart_version(name):
    tree = output("git", "rev-parse", f"HEAD:{packaging(name)}/chart")
    return "0.0.0-h" + tree


def schema_sources():
    return [Path("applications") / owner / "crds" for owner in APPLICATIONS]


def assemble_bundle(bundle):
    components = bundle / "components"
    components.mkdir(parents=True)
    for image in COMPONENTS:
        path = ROOT / "components" / (image + ".yaml")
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
    parts.extend(output("git", "rev-parse", f"HEAD:{ROOT}/components/{name}.yaml") for name in COMPONENTS)
    parts.extend(image_tag(name) for name in COMPONENTS)
    parts.extend(chart_version(name) for name in CHARTS)
    return hashlib.sha256("\n".join(parts).encode()).hexdigest()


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
    cli = before == "0" * 40 or bool(output(
        "git", "diff", "--name-only", before, "HEAD", "--", "Makefile", "go.mod", "go.sum", ".github/go-version",
        "configuration", *INTENT_APIS, *schema_inputs(), "integrations", "infrastructure", ".github/workflows/ci.yml",
        *(ROOT / "components" / (name + ".yaml") for name in COMPONENTS),
        ":(exclude,glob)**/*_test.go", ":(exclude,glob)**/*.md"))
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


def verify_image(name, ref):
    digest, index = manifest(f"{REGISTRY}/images/{name}{ref}")
    platforms = [item["platform"] for item in index["manifests"] if "platform" in item]
    require({"amd64", "arm64"} <= {p["architecture"] for p in platforms if p["os"] == "linux"},
            f"Missing Linux architecture for {name}")
    return digest


def chart(name, work):
    version = chart_version(name)
    repo = f"{REGISTRY}/charts/{name}"
    ref = f"{repo}:{version}"
    digest, descriptor = manifest(ref, optional=True)
    filename = f"{name}-{version}.tgz"
    status = "reused"
    if not digest:
        status = "published"
        run("helm", "package", packaging(name) / "chart", "--version", version, "-d", work)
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
        package = chart_name(name)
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
        run("helm", "lint", packaging(name) / "chart", "-f", "-", input=values, text=True)
        rendered = run("helm", "template", spec["releaseName"], archives[package],
                       "--namespace", release["metadata"]["namespace"], "-f", "-",
                       input=values, stdout=subprocess.PIPE, text=True).stdout
        require(rendered.strip(), f"Empty Helm render for {name}")
        print(f"::group::Rendered {name}\n{rendered}\n::endgroup::")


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
