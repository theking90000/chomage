"""Offline publication checks. Run python3 .github/test_packages.py from the repository root."""

import json
from pathlib import Path
import shutil
import tempfile
import unittest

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

    def test_one_directory_can_define_several_images(self):
        with tempfile.TemporaryDirectory() as work:
            app = Path(work) / "http"
            shutil.copytree("applications/http", app)
            (app / "Containerfile").write_text("FROM scratch")
            (app / "Other").write_text("FROM scratch")
            (app / "release.json").write_text(json.dumps({
                "images": {"image": "Containerfile", "other": "Other"}}))
            package = packages.package(app)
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
