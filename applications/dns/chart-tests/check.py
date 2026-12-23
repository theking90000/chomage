"""Exercise the packaged chart offline using a synthetic controller image pin."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[1]
UPSTREAM = "upstream/dnsendpoints.externaldns.k8s.io.yaml"
CRD_HASH = "96f4383d550a04d7c78b3312edc6e0f9dab9777d8195ff4cfdc76a0ca9587bbe"
WRITER = "registry.k8s.io/external-dns/external-dns@sha256:1854499e2b08cee47c40a08e356bff20dcb192dbcfde8378fc3f900f12cad5a3"
IMAGE = {"repository": "registry.example.org/images/dns", "digest": "sha256:" + "a" * 64}


def helm(*args, reject=False):
    result = subprocess.run(["helm", *args], env={**os.environ, "KUBECONFIG": os.devnull},
                            text=True, capture_output=True)
    if bool(result.returncode) != reject:
        raise AssertionError(result.stderr or result.stdout)
    return result.stdout


class DNSChart(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(temp.cleanup)
        chart = shutil.copytree(ROOT / "chart", Path(temp.name) / "chart")
        values = chart / "values.yaml"
        values.write_text(yaml.safe_dump({**yaml.safe_load(values.read_text()), "image": IMAGE}))
        cls.app, *cls.objects = yaml.safe_load_all((ROOT / "examples/dns.yaml").read_text())
        helm("package", chart, "-d", temp.name)
        cls.archive = Path(temp.name) / f'dns-{cls.app["spec"]["version"]}.tgz'
        helm("lint", "--strict", cls.archive)

    def test_definitions(self):
        registry = yaml.safe_load((ROOT / "examples/registry.yaml").read_text())
        self.assertEqual(self.app["spec"]["package"],
                         {"name": registry["spec"]["apiGroups"]["dns.chomage.dev"],
                          "registry": registry["metadata"]["name"]})
        self.assertEqual(self.app["spec"]["namespace"], "isolated")
        definitions = list(yaml.safe_load_all(helm("show", "crds", self.archive)))
        self.assertCountEqual([d["spec"]["names"]["kind"] for d in definitions], ["DNSZone", "DNSRecord"])
        for obj in self.objects:
            spec, = [d["spec"] for d in definitions if d["spec"]["names"]["kind"] == obj["kind"]]
            version, = spec["versions"]
            self.assertEqual(obj["apiVersion"], spec["group"] + "/" + version["name"])
            self.assertEqual(spec["scope"], "Namespaced")
            self.assertEqual(version["subresources"], {"status": {}})
            schema = version["schema"]["openAPIV3Schema"]["properties"]["spec"]
            self.assertTrue(set(schema["required"]) <= obj["spec"].keys() <= schema["properties"].keys())
        annotations = yaml.safe_load(helm("show", "chart", self.archive))["annotations"]
        self.assertEqual(json.loads(annotations["chomage.dev/upstream-crds"]), [UPSTREAM])
        self.assertEqual(annotations["dns.chomage.dev/external-dns-image"], WRITER)
        self.assertIn(f"FROM {WRITER} AS externaldns", (ROOT / "Containerfile").read_text())
        with tarfile.open(self.archive) as archive:
            upstream = archive.extractfile("dns/" + UPSTREAM).read()
            self.assertEqual(hashlib.sha256(upstream).hexdigest(), CRD_HASH)

    def test_controller_and_pinned_writer(self):
        for installation in ["", self.app["spec"]["values"]["installationID"]]:
            options = ["--set-string", "installationID=" + installation] if installation else []
            obj, = yaml.safe_load_all(helm("template", "dns", self.archive, "--namespace", "chomage-app-dns", *options))
            self.assertEqual(obj["kind"], "Deployment")
            pod = obj["spec"]["template"]["spec"]
            self.assertFalse(pod["automountServiceAccountToken"])
            self.assertNotIn("serviceAccountName", pod)
            self.assertNotIn("initContainers", pod)
            container, = pod["containers"]
            self.assertEqual(container["image"], IMAGE["repository"] + "@" + IMAGE["digest"])
            self.assertEqual(container["env"], [{"name": "INSTALLATION_ID", "value": installation}])
            self.assertEqual(obj["spec"]["strategy"]["type"], "Recreate")
            self.assertEqual(container["volumeMounts"][0], {"name": "credentials", "readOnly": True,
                                                          "mountPath": "/var/run/dns/credentials"})
            self.assertFalse(container["securityContext"]["allowPrivilegeEscalation"])
            credentials, volume = pod["volumes"]
            self.assertEqual(credentials["secret"], {"secretName": "dns-credentials", "optional": True})
            token, ca = volume["projected"]["sources"]
            self.assertEqual(token, {"serviceAccountToken": {"path": "token", "expirationSeconds": 3600}})
            self.assertEqual(ca["configMap"]["name"], "kube-root-ca.crt")
        for override in ["publish=true", "installationID=invalid", "image.digest=latest", "token=invalid"]:
            helm("template", "dns", self.archive, "--set", override, reject=True)


if __name__ == "__main__":
    unittest.main()
