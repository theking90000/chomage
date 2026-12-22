#!/usr/bin/env python3
"""Verify a local dashboard OCI layout against an independently held index digest."""

import argparse
import gzip
import hashlib
import json
import re
import tarfile
from pathlib import Path

INDEX = "application/vnd.oci.image.index.v1+json"
MANIFEST = "application/vnd.oci.image.manifest.v1+json"
CONFIG = "application/vnd.oci.image.config.v1+json"
LAYER = "application/vnd.oci.image.layer.v1.tar+gzip"
REF = "org.opencontainers.image.ref.name"
SERVER = "/usr/local/bin/dashboard"
MACHINES = {"amd64": 62, "arm64": 183}  # ELF e_machine
FORBIDDEN = {".git", ".ssh", ".aws", ".npmrc", ".gitconfig", "kubeconfig", "talosconfig",
             "id_ed25519", "id_rsa", "node", "go"}


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def audit(layout, expected):
    """Follow and hash every descriptor locally. Never extract or execute an image."""
    seen = set()

    def blob(desc, media):
        require(desc["mediaType"] == media and "urls" not in desc, f"expected local {media}")
        pin = desc["digest"]
        require(re.fullmatch(r"sha256:[0-9a-f]{64}", pin), "invalid OCI digest")
        path = layout / "blobs/sha256" / pin[7:]
        require(path.is_file() and path.stat().st_size == desc["size"], f"invalid size for {pin}")
        with path.open("rb") as stream:
            actual = hashlib.file_digest(stream, "sha256")
        require(actual.hexdigest() == pin[7:], f"corrupt OCI blob {pin}")
        seen.add(path.name)
        return path

    def index(path):
        doc = json.loads(path.read_bytes())
        require(doc["mediaType"] == INDEX and doc["schemaVersion"] == 2, "invalid OCI index")
        return doc["manifests"]

    require(not layout.is_symlink() and not any(p.is_symlink() for p in layout.rglob("*")),
            "unexpected link in OCI layout")
    require({p.name for p in layout.iterdir()} == {"oci-layout", "index.json", "blobs"}
            and {p.name for p in (layout / "blobs").iterdir()} == {"sha256"}, "unexpected OCI files")
    require(json.loads((layout / "oci-layout").read_bytes()) == {"imageLayoutVersion": "1.0.0"},
            "unexpected OCI layout version")
    descriptor, = index(layout / "index.json")
    require(descriptor["annotations"][REF] == "dashboard" and descriptor["digest"] == expected,
            "dashboard index digest mismatch")
    manifests = index(blob(descriptor, INDEX))
    require([d["platform"]["architecture"] for d in manifests] == list(MACHINES),
            "expected linux/amd64 and linux/arm64 exactly once")
    for desc in manifests:
        arch = desc["platform"]["architecture"]
        require(desc["platform"]["os"] == "linux", "expected a Linux image")
        manifest = json.loads(blob(desc, MANIFEST).read_bytes())
        require(manifest["mediaType"] == MANIFEST and manifest["schemaVersion"] == 2,
                "invalid image manifest")
        cfg = json.loads(blob(manifest["config"], CONFIG).read_bytes())
        require(cfg["os"] == "linux" and cfg["architecture"] == arch, "wrong target platform")
        settings = cfg["config"]
        require(settings["User"] == "65532:65532" and settings["Entrypoint"] == [SERVER]
                and not settings.get("Cmd") and not settings.get("ExposedPorts"), "unsafe image defaults")
        paths = {SERVER[1:], "opt/chomage/web/index.html"}
        for layer, diff in zip(manifest["layers"], cfg["rootfs"]["diff_ids"], strict=True):
            path = blob(layer, LAYER)
            with gzip.open(path) as stream:
                require("sha256:" + hashlib.file_digest(stream, "sha256").hexdigest() == diff,
                        "uncompressed layer digest mismatch")
            with tarfile.open(path, "r|gz") as archive:
                for entry in archive:
                    name = Path(entry.name)
                    require(not name.is_absolute() and ".." not in name.parts and not entry.mode & 0o6000
                            and not name.name.startswith(".wh.") and not FORBIDDEN.intersection(name.parts)
                            and name.suffix not in {".key", ".agekey"}, "unexpected runtime file")
                    require(entry.name not in {"usr/bin/git", "usr/bin/ssh"}, "unexpected Git tooling")
                    if entry.name not in paths:
                        continue
                    require(entry.isfile() and entry.uid == 0, f"invalid runtime file {entry.name}")
                    if entry.name != "opt/chomage/web/index.html":
                        head = archive.extractfile(entry).read(20)
                        require(head[:6] == b"\x7fELF\x02\x01" and entry.mode & 1
                                and int.from_bytes(head[18:20], "little") == MACHINES[arch],
                                f"wrong executable for {arch} at {entry.name}")
                    paths.remove(entry.name)
        require(not paths, f"missing runtime files {paths}")
        print(f"linux/{arch} {desc['digest']}")
    require(seen == {p.name for p in (layout / "blobs/sha256").iterdir()}, "unreferenced OCI blobs")
    print(f"dashboard {expected}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("layout", type=Path)
    parser.add_argument("digest", help="trusted sha256:… of the portable image index")
    args = parser.parse_args()
    try:
        audit(args.layout, args.digest)
    except (OSError, ValueError, KeyError, TypeError, tarfile.TarError, EOFError) as err:
        parser.error(str(err))
