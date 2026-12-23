"""Offline publication checks. Run python3 .github/test_packages.py from the repository root."""

import contextlib
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest import mock

import yaml

import packages


class Discovery(unittest.TestCase):
    def test_only_selected_packages_change(self):
        apps = packages.discover()
        self.assertEqual(apps["http"].images, {})
        self.assertEqual(apps["dashboard"].images, {"image": "Containerfile"})
        self.assertNotIn(apps["dashboard"], packages.select(apps))
        self.assertEqual(packages.select(apps, "dashboard"), [apps["dashboard"]])
        self.assertEqual(packages.select(apps, changes=["applications/http/chart/values.yaml"]),
                         [apps["http"]])
        self.assertEqual(packages.select(apps, changes=["applications/dashboard/Containerfile"]), [])
        self.assertEqual(packages.select(apps, changes=["applications/new/DESIGN.md"]), [])
        with self.assertRaises(ValueError):
            packages.select(apps, "../http")

    def test_design_only_and_protected_destinations(self):
        with tempfile.TemporaryDirectory() as work, contextlib.chdir(work):
            Path("distribution").mkdir()
            Path("distribution/components.json").write_text(
                '[{"application":"core","images":["operator"]}]')
            app = Path("applications/operator")
            app.mkdir(parents=True)
            (app / "DESIGN.md").write_text("# Proposal")
            self.assertEqual(packages.discover(), {})
            (app / "release.json").write_text("{}")
            (app / "chart").mkdir()
            (app / "chart/Chart.yaml").write_text("name: operator\nversion: 1.0.0\n")
            with self.assertRaisesRegex(ValueError, "reserved"):
                packages.discover()

    def test_one_directory_can_define_several_images(self):
        with tempfile.TemporaryDirectory() as work:
            app = Path(work) / "http"
            shutil.copytree("applications/http", app)
            (app / "Containerfile").write_text("FROM scratch")
            (app / "Other").write_text("FROM scratch")
            (app / "release.json").write_text(json.dumps({
                "images": {"image": "Containerfile", "other": "Other"}}))
            package = packages.package(app)
            self.assertEqual(packages.select({"http": package}, changes=["applications/http/Other"]),
                             [package])
            self.assertEqual(package.image("example.org", "image"), "example.org/images/http")
            self.assertEqual(package.image("example.org", "other"), "example.org/images/http/other")
            for bad in ({"images": {"../other": "Other"}}, {"images": {"other": "../Other"}},
                        {"images": {"image": "/etc/passwd"}}, {"images": {"image": "absent"}},
                        {"manualOnly": "false"}, {"repository": "example.org/foreign"}):
                (app / "release.json").write_text(json.dumps(bad))
                with self.subTest(bad=bad), self.assertRaises(ValueError):
                    packages.package(app)
            (app / "release.json").write_text('{"images":{"image":"Other","image":"Containerfile"}}')
            with self.assertRaisesRegex(ValueError, "Duplicate"):
                packages.package(app)
            (app / "release.json").write_text("{}")
            (app / "chart/foreign").symlink_to("../Other")
            with self.assertRaisesRegex(ValueError, "links"):
                packages.package(app)

    def test_cannot_claim_another_charts_name(self):
        with tempfile.TemporaryDirectory() as work:
            app = Path(work) / "other"
            shutil.copytree("applications/http", app)
            with self.assertRaisesRegex(ValueError, "unique Application directory"):
                packages.package(app)


class Module(unittest.TestCase):
    def test_isolated_go_check(self):
        with tempfile.TemporaryDirectory() as work, mock.patch.dict(os.environ, GOWORK="/missing/go.work"):
            app = Path(work) / "http"
            (app / "chart").mkdir(parents=True)
            (app / "chart/Chart.yaml").write_text("name: http\nversion: 1.0.0\n")
            (app / "release.json").write_text("{}")
            package = packages.package(app)
            with mock.patch.object(packages, "run") as run:
                packages.check(package)
                run.assert_not_called()

            (app / "go.mod").write_text("module example.org/http\ngo 1.22\n")
            (app / "main.go").write_text("package main\nfunc main() {}\n")
            (app / "main_test.go").write_text("""package main

import (
    "os"
    "testing"
)

func TestLocation(t *testing.T) {
    if _, err := os.Stat("../parent"); !os.IsNotExist(err) || os.Getenv("GOWORK") != "off" {
        t.Fatal("package was not isolated")
    }
}
""")
            (app.parent / "parent").touch()
            packages.check(package)
            with (app / "go.mod").open("a") as mod:
                mod.write("replace example.org/shared => ../shared\n")
            with self.assertRaisesRegex(ValueError, "local Go replacements"):
                packages.check(package)


def layout(root):
    """Two empty image manifests, with local content-addressed configs."""
    blobs = root / "blobs/sha256"
    blobs.mkdir(parents=True)
    (root / "oci-layout").write_text('{"imageLayoutVersion":"1.0.0"}')

    def blob(media, data):
        data = json.dumps(data).encode()
        pin = packages.digest(data)
        (blobs / pin[7:]).write_bytes(data)
        return {"digest": pin, "mediaType": media, "size": len(data)}

    children = []
    for arch in ("amd64", "arm64"):
        platform = {"architecture": arch, "os": "linux"}
        labels = {"org.opencontainers.image.title": "dashboard/image"}
        config = blob("application/vnd.oci.image.config.v1+json",
                      {**platform, "config": {"Labels": labels}, "rootfs": {"type": "layers", "diff_ids": []}})
        media = "application/vnd.oci.image.manifest.v1+json"
        image = blob(media, {"schemaVersion": 2, "mediaType": media, "config": config, "layers": []})
        children.append({**image, "platform": platform})
    media = "application/vnd.oci.image.index.v1+json"
    descriptor = blob(media, {"schemaVersion": 2, "mediaType": media, "manifests": children})
    (root / "index.json").write_text(json.dumps({"schemaVersion": 2, "manifests": [descriptor]}))
    return descriptor["digest"]


class Publication(unittest.TestCase):
    def test_pins_are_inside_the_chart_and_broken_image_is_rejected(self):
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            image = work / "images/image"
            pin = layout(image)
            archive, pins = packages.assemble(packages.discover()["dashboard"], "example.org/repo", work)
            repository = "example.org/repo/images/dashboard"
            values = yaml.safe_load(subprocess.check_output(["helm", "show", "values", archive]))
            self.assertEqual(values["image"], {"repository": repository, "digest": pin, "pullSecrets": []})
            self.assertEqual(pins, {repository: pin})
            with self.assertRaisesRegex(ValueError, "Expected image"):
                packages.image_digest(image, "other/image")
            (image / "blobs/sha256" / pin[7:]).write_bytes(b"wrong index")
            with self.assertRaisesRegex(ValueError, "Corrupt"):
                packages.image_digest(image, "dashboard/image")

    def test_tag_collisions_never_authorize_image_or_chart_writes(self):
        app = packages.discover()["dashboard"]
        repo = "example.org/images/dashboard"
        with tempfile.TemporaryDirectory() as tmp, mock.patch.dict(sys.modules, oci=mock.Mock()):
            work = Path(tmp)
            pin = layout(work / "images/image")
            archive, _ = packages.assemble(app, "example.org", work)
            sys.modules["oci"].manifest.side_effect = [(None, {}), ("other", {})]
            with mock.patch.object(packages, "run") as run, self.assertRaisesRegex(ValueError, "overwrite"):
                packages.publish(app, "example.org", work, archive, {repo: pin})
            run.assert_not_called()

    def test_interrupted_chart_upload_and_version_collision(self):
        app = packages.discover()["http"]
        with tempfile.TemporaryDirectory() as tmp, mock.patch.dict(sys.modules, oci=mock.Mock()):
            work = Path(tmp)
            archive = work / f"http-{app.version}.tgz"
            uploaded = work / "remote.tgz"
            writes = []

            def pack(body, epoch):
                with tarfile.open(archive, "w:gz") as chart:
                    entry = tarfile.TarInfo("http/Chart.yaml")
                    entry.mtime, entry.size = epoch, len(body)
                    chart.addfile(entry, io.BytesIO(body))

            def manifest(ref, optional=False):
                if not uploaded.exists():
                    self.assertTrue(optional)
                    return None, {}
                return "manifest", {"layers": [{"mediaType": "application/vnd.cncf.helm.chart.content.v1.tar+gzip",
                                                "digest": packages.digest(uploaded.read_bytes())}]}

            def helm(tool, command, *args):
                self.assertEqual(tool, "helm")
                if command == "push":
                    writes.append(args)
                    shutil.copyfile(archive, uploaded)
                    raise TimeoutError("response lost")
                self.assertEqual(command, "pull")
                shutil.copyfile(uploaded, Path(args[-1]) / archive.name)

            sys.modules["oci"].manifest.side_effect = manifest
            with mock.patch.object(packages, "run", helm):
                pack(b"same", 1)
                with self.assertRaises(TimeoutError):
                    packages.publish(app, "example.org", work, archive, {})
                pack(b"same", 2)
                packages.publish(app, "example.org", work, archive, {})
                pack(b"changed", 3)
                with self.assertRaisesRegex(ValueError, "different contents"):
                    packages.publish(app, "example.org", work, archive, {})
                self.assertEqual(len(writes), 1)


if __name__ == "__main__":
    unittest.main()
