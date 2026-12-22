#!/usr/bin/env python3
"""Build, smoke-test and export the dashboard locally with rootless Podman."""

import argparse
import json
import os
import re
import secrets
import shutil
import subprocess
import tempfile
import time
from pathlib import Path

from audit_image import INDEX, REF, SERVER, audit, digest, require

ROOT = Path(__file__).resolve().parents[2]
RECIPE = "applications/dashboard/Containerfile"
IGNORE = RECIPE + ".dockerignore"
# Linux children of the Alpine 3.25.0 index pinned in Containerfile. Selecting
# by child digest keeps Podman's host and target names distinct in local storage.
ALPINE = {
    "amd64": "9a02d613f3a6d99870f9a9dd74a8cd2fe7cd1e61ff8d0b44381464e26b8b8d0d",
    "arm64": "ca854714302d4ae20c984954864dd1e314230ddbf2164d78300429d975f9c306",
}
EMULATOR = {"amd64": "qemu-x86_64-static", "arm64": "qemu-aarch64-static"}


def stage(context):
    """Only indexed, regular public input blobs can enter the build context."""
    def git(*args):
        return subprocess.check_output(
            ["git", "--no-lazy-fetch", "--no-replace-objects", "--literal-pathspecs", *args],
            cwd=ROOT, env={"PATH": os.environ["PATH"], "GIT_CONFIG_NOSYSTEM": "1",
                           "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_ALLOW_PROTOCOL": ""})

    ignore = git("cat-file", "blob", ":" + IGNORE)
    rules = [s for s in ignore.decode().splitlines() if s and not s.startswith("#")]
    require(rules and rules.pop(0) == "**", "expected default-deny context")
    owners = "distribution/applications.txt"
    selection = git("cat-file", "blob", ":" + owners)
    rules.remove("!" + owners)
    rules.remove("!applications/*/crds/*.yaml")
    paths = {IGNORE, RECIPE, owners}
    for owner in selection.decode().strip().split("\n"):
        require(re.fullmatch(r"[a-z][a-z0-9-]*", owner), "invalid CRD owner")
        prefix = f"applications/{owner}/crds/"
        files = git("ls-files", "-z", "--", prefix).decode().split("\0")[:-1]
        schemas = [f for f in files if f.endswith(".yaml")]
        require(schemas and all(re.fullmatch(re.escape(prefix) + r"[a-zA-Z0-9][a-zA-Z0-9_.-]*\.yaml", f)
                                for f in schemas), "missing or unsafe CRD source")
        paths.update(schemas)
    for rule in rules:
        require(re.fullmatch(r"!(?:[\w-]+/)*[\w-]+(?:\.[\w-]+)*\."
                             r"(?:go|mod|sum|json|html|tsx?|css|sha256)", rule, re.ASCII),
                "expected one exact build source per inclusion")
        paths.add(rule[1:])
    entries = git("ls-files", "--stage", "-z", "--", *sorted(paths))
    for entry in entries.decode().split("\0")[:-1]:
        mode, oid, number, name = entry.split()
        require((mode, number) == ("100644", "0") and name in paths, "unsafe image source")
        paths.remove(name)
        destination = context / name
        destination.parent.mkdir(parents=True, exist_ok=True)
        destination.write_bytes(git("cat-file", "blob", oid))
        destination.chmod(0o644)
    require(not paths and (context / IGNORE).read_bytes() == ignore and (context / owners).read_bytes() == selection,
            "missing or changed Git index inputs")
    lock = json.loads((context / "applications/dashboard/frontend/package-lock.json").read_bytes())
    for name, package in lock["packages"].items():
        if name:
            require(package.get("resolved", "").startswith("https://registry.npmjs.org/")
                    and package.get("integrity", "").startswith("sha512-"), "unlocked npm input")


def podman(*args, capture=False, **kwargs):
    result = subprocess.run(["podman", "--remote=false", *args], check=True,
                            stdout=subprocess.PIPE if capture else None, **kwargs)
    return result.stdout.strip() if capture else None


def smoke(image, arch, host, temp):
    run, prefix, command = [], [], []
    if host != arch:
        exe = shutil.which(EMULATOR[arch])
        require(exe, f"install {EMULATOR[arch]} for the foreign smoke test")
        # Relabel only a private copy. The emulator never enters an image layer.
        local = shutil.copy(exe, temp / "emulator")
        run = ["--entrypoint=/emulator", f"--volume={local}:/emulator:ro,Z"]
        prefix, command = ["/emulator"], [SERVER]
    container = podman(
        "run", "--rm", "--detach", "--pull=never", f"--platform=linux/{arch}",
        "--http-proxy=false", "--network=none", "--cap-drop=ALL", "--security-opt=no-new-privileges",
        "--read-only", "--read-only-tmpfs=false", "--tmpfs=/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777",
        "--pids-limit=64", *run, image, *command, capture=True)

    def execute(*args):
        return podman("exec", container, *prefix, *args, capture=True, timeout=15)

    def get(path):
        return execute("/bin/busybox", "wget", "-qO-", "http://127.0.0.1:8080/" + path)

    try:
        for attempt in range(10):
            try:
                execute(SERVER, "health")
                break
            except subprocess.CalledProcessError:
                if attempt == 9:
                    raise
                time.sleep(0.25)
        require(execute("/bin/busybox", "id", "-u") == b"65532", "unexpected dashboard UID")
        page = get("").decode()
        assets = re.findall(r'"\./(assets/[\w-]+\.(?:css|js))"', page)
        require({Path(p).suffix for p in assets} == {".css", ".js"} and all(get(p) for p in assets),
                "missing dashboard assets")
        print(f"linux/{arch} smoke passed ({EMULATOR[arch] if prefix else 'native'})")
    finally:
        podman("stop", "--ignore", "--time=3", container, capture=True)


def write_index(layout, images):
    # Each podman save compresses layers for distribution. Use the resulting
    # child digests, never Podman's uncompressed local manifest or image ID.
    blobs = layout / "blobs/sha256"
    blobs.mkdir(parents=True)
    children = []
    for arch, source in images.items():
        desc, = json.loads((source / "index.json").read_bytes())["manifests"]
        desc.pop("annotations", None)
        desc["platform"] = {"os": "linux", "architecture": arch}
        children.append(desc)
        for blob in (source / "blobs/sha256").iterdir():
            blob.replace(blobs / blob.name)

    def encode(manifests):
        return json.dumps({"schemaVersion": 2, "mediaType": INDEX, "manifests": manifests},
                          sort_keys=True, separators=(",", ":")).encode()

    index = encode(children)
    pin = digest(index)
    (blobs / pin[7:]).write_bytes(index)
    descriptor = {"mediaType": INDEX, "size": len(index), "digest": pin, "annotations": {REF: "dashboard"}}
    (layout / "index.json").write_bytes(encode([descriptor]))
    (layout / "oci-layout").write_text('{"imageLayoutVersion":"1.0.0"}\n')
    return pin


def build(output, offline, no_cache):
    require(not output.exists() and not output.is_symlink(), "choose a new output directory")
    with tempfile.TemporaryDirectory(prefix="chomage-image-", dir=output.parent) as directory:
        temp = Path(directory).resolve()
        context = temp / "context"
        stage(context)
        auth = temp / "auth.json"
        auth.write_text('{"auths":{}}\n')
        os.environ["REGISTRY_AUTH_FILE"] = str(auth)
        info = podman("info", "--format", "{{.Host.Security.Rootless}} {{.Host.Arch}}", capture=True)
        rootless, host = info.decode().split()
        require(rootless == "true" and host in ALPINE, "use native rootless Podman on Linux amd64 or arm64")
        tag = "localhost/chomage-dashboard:packaging-" + secrets.token_hex(6)
        images = {}
        options = ["--pull=never", "--network=none"] if offline else ["--pull=missing"]
        if no_cache:
            options.append("--no-cache")
        for arch, base in ALPINE.items():
            image = tag + "-" + arch
            podman("build", "--http-proxy=false", "--identity-label=false",
                   "--format=oci", "--timestamp=0", "--layers", f"--platform=linux/{arch}", *options,
                   "--build-arg", f"BUILDPLATFORM=linux/{host}", "--build-arg", f"TARGETARCH={arch}",
                   "--build-arg", f"TARGET_BASE=docker.io/library/alpine@sha256:{base}",
                   "--file", context / RECIPE, "--ignorefile", context / IGNORE, "--tag", image, context)
            smoke(image, arch, host, temp)
            images[arch] = temp / arch
            podman("save", "--format=oci-dir", "--output", images[arch], image)
        layout = temp / "oci"
        pin = write_index(layout, images)
        audit(layout, pin)
        podman("manifest", "create", tag, capture=True)
        for arch in images:
            podman("manifest", "add", tag, "containers-storage:" + tag + "-" + arch, capture=True)
        layout.rename(output)
        print(f"Local Podman manifest {tag}\nPortable oci:{output}:dashboard\nIndex {pin}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="new OCI layout directory under an existing parent")
    cache = parser.add_mutually_exclusive_group()
    cache.add_argument("--stage-only", action="store_true", help="prepare a restricted build context for CI")
    cache.add_argument("--offline", action="store_true", help="use only previously cached build layers")
    cache.add_argument("--no-cache", action="store_true", help="rebuild all layers to check repeatability")
    args = parser.parse_args()
    os.umask(0o022)
    try:
        if args.stage_only:
            args.output.mkdir()
            stage(args.output)
        else:
            build(args.output, args.offline, args.no_cache)
    except (OSError, ValueError, subprocess.SubprocessError) as err:
        parser.error(str(err))
