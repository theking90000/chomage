"""Resolve the distribution's image names to Application-owned build recipes."""

from dataclasses import dataclass
import json
from pathlib import Path
import re
import runpy
import sys

ROOT = Path("distribution")

# Components that read or validate a whole instance also compile its typed projection.
INSTANCE_PACKAGES = ("infrastructure/bootstrap/instance", "configuration/transactions",
                     "applications/core/declarations", "applications/networking/api",
                     "applications/networking/plan", "applications/updater/api")


@dataclass(frozen=True)
class Image:
    application: Path
    source: Path
    packages: tuple
    packaging: Path
    chart: str
    controller: bool = False


def controller(app, source, *packages):
    dependencies = ("integrations/kubernetes/controller", "integrations/flux/source", *packages)
    return Image(app, app / source, dependencies, Path("packaging/controller"), "operator", True)


def service(app, *packages):
    return Image(app, app, packages, app, app.name)


def require(ok, message):
    if not ok:
        sys.exit(message)


def inventory():
    apps = json.loads((ROOT / "components.json").read_text())
    known = {app["application"] for app in apps}
    require(len(known) == len(apps) and all(re.fullmatch(r"[a-z][a-z0-9-]*", name) for name in known)
            and all(app["images"] for app in apps), "Invalid Application in distribution/components.json")
    return apps


def recipes(app):
    # Only load code from Applications named in the product's distribution.
    directory = Path("applications") / app["application"]
    path = directory / "build.py"
    require(path.is_file() and not path.is_symlink(), f"Expected a regular build file: {path}")
    images = runpy.run_path(str(path))["images"](directory)
    require(set(images) == set(app["images"]), f"Image names in {path} disagree with distribution/components.json")
    return images


def select_components(owners):
    apps = inventory()
    require(owners == sorted(set(owners)),
            "Expected a sorted list of unique Application names in distribution/applications.txt")
    require(set(owners) <= {app["application"] for app in apps}, "Unknown distribution Application")
    components = {}
    for app in apps:
        name = app["application"]
        if name not in owners:
            require(not app.get("required"), f"Distribution requires {name}")
            continue
        for dependency in app.get("requires", []):
            require(dependency in owners, f"{name} requires {dependency}")
        images = recipes(app)
        for image in app["images"]:
            require(re.fullmatch(r"[a-z][a-z0-9-]*", image) and image not in components,
                    f"Invalid or duplicate component {image}")
            components[image] = images[image]
    return components


if __name__ == "__main__":
    # A local make target and a sparse CI checkout need only the owning recipe.
    name = sys.argv[1]
    matches = [app for app in inventory() if name in app["images"]]
    require(len(matches) == 1, f"Expected one Application providing {name}")
    print(recipes(matches[0])[name].source)
