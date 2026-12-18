"""Offline contract checks for the dashboard package and public Application."""

import copy
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[1]
CHART = ROOT / "chart"
EXAMPLE = ROOT / "examples" / "console.yaml"
RELEASE = "console"
NAMESPACE = "dashboard-system"
VERSION = "1.37.1"


def run(*command, values=None, reject=False):
    result = subprocess.run(
        command,
        input=yaml.safe_dump(values) if values is not None else "",
        capture_output=True,
        text=True,
        env={**os.environ, "KUBECONFIG": os.devnull},
        check=False,
    )
    if bool(result.returncode) != reject:
        raise AssertionError(f"Unexpected result from {command}: {result.stderr or result.stdout}")
    return result.stderr if reject else result.stdout


def render(values, reject=False, release=RELEASE):
    result = run("helm", "template", release, CHART, "--namespace", NAMESPACE,
                 "--kube-version", VERSION, "-f", "-", values=values, reject=reject)
    return result if reject else list(yaml.safe_load_all(result))


def documents(resources, kind):
    return [doc for doc in resources if doc["kind"] == kind]


def one(resources, kind):
    [item] = documents(resources, kind)
    return item


def container(resources):
    [item] = one(resources, "Deployment")["spec"]["template"]["spec"]["containers"]
    return item


def credential_volume(role, name):
    return {"name": role, "projected": {"defaultMode": 0o440, "sources": [{"secret": {
        "name": name, "optional": False,
        "items": [{"key": k, "path": k} for k in ("repository", "identity", "known_hosts")],
    }}]}}


class DashboardChart(unittest.TestCase):
    def setUp(self):
        self.instance = yaml.safe_load(EXAMPLE.read_text())
        self.public = self.instance["spec"]["values"]
        # The platform adds these references only to an authorized release.
        self.values = {
            **copy.deepcopy(self.public),
            "binding": "chomage-sync/chomage",
            "git": {"readerSecret": "console-reader"},
        }

    def test_packaged_chart_keeps_validation_and_templates(self):
        with tempfile.TemporaryDirectory(dir=ROOT / "chart-tests") as temp:
            run("helm", "package", CHART, "--destination", temp)
            [archive] = Path(temp).glob("dashboard-*.tgz")
            command = ("helm", "template", RELEASE, archive, "--namespace", NAMESPACE,
                       "--kube-version", VERSION, "-f", "-")
            packaged = run(*command, values=self.values)
            self.assertEqual(list(yaml.safe_load_all(packaged)), render(self.values))
            self.values["image"]["digest"] = "untagged"
            self.assertIn("schema", run(*command, values=self.values, reject=True))

    def test_strict_lint_and_default_access(self):
        run("helm", "lint", CHART, "--strict", "--kube-version", VERSION, "-f", "-", values=self.values)
        resources = render(self.values)
        self.assertCountEqual([doc["kind"] for doc in resources], ["Deployment", "NetworkPolicy"])
        for kind in ("Deployment", "NetworkPolicy"):
            doc = one(resources, kind)
            self.assertEqual(doc["metadata"]["namespace"], NAMESPACE)
            self.assertEqual(doc["metadata"]["name"], RELEASE)
        spec = one(resources, "Deployment")["spec"]
        self.assertEqual(spec["replicas"], 1)
        self.assertEqual(spec["strategy"]["type"], "Recreate")
        policy = one(resources, "NetworkPolicy")["spec"]
        self.assertEqual(policy["podSelector"], spec["selector"])
        self.assertEqual(policy["policyTypes"], ["Ingress"])
        self.assertEqual(policy["ingress"], [])
        pod = spec["template"]["spec"]
        self.assertTrue(pod["automountServiceAccountToken"])
        self.assertEqual(pod["serviceAccountName"], RELEASE)
        self.assertFalse(pod["enableServiceLinks"])
        for key in ["hostNetwork", "hostPID", "hostIPC", "initContainers"]:
            self.assertFalse(pod.get(key))
        self.assertEqual(pod["securityContext"], {
            "runAsNonRoot": True, "runAsUser": 65532, "runAsGroup": 65532, "fsGroup": 65532,
            "seccompProfile": {"type": "RuntimeDefault"},
        })
        app = container(resources)
        self.assertNotIn("ports", app)
        self.assertEqual(app["image"], self.values["image"]["repository"] + "@" + self.values["image"]["digest"])
        self.assertEqual(app["command"], ["/usr/local/bin/dashboard"])
        for key in ["startupProbe", "readinessProbe", "livenessProbe"]:
            self.assertEqual(app[key]["exec"]["command"], ["/usr/local/bin/dashboard", "health"])
        self.assertEqual(app["securityContext"], {
            "allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True, "capabilities": {"drop": ["ALL"]},
        })
        for key in ["requests", "limits"]:
            self.assertCountEqual(app["resources"][key], ["cpu", "memory", "ephemeral-storage"])
        self.assertNotIn("env", app)
        self.assertNotIn("envFrom", app)
        self.assertEqual(spec["template"]["metadata"]["annotations"], {
            "chomage.dev/kustomization": self.values["binding"],
        })
        self.assertEqual(app["volumeMounts"], [
            {"name": "binding", "mountPath": "/var/run/chomage/binding", "readOnly": True},
            {"name": "reader", "mountPath": "/var/run/chomage/reader", "readOnly": True},
            {"name": "scratch", "mountPath": "/tmp"},
        ])
        self.assertEqual(pod["volumes"], [
            {"name": "binding", "downwardAPI": {"defaultMode": 0o440, "items": [{
                "path": "kustomization",
                "fieldRef": {"fieldPath": "metadata.annotations['chomage.dev/kustomization']"},
            }]}},
            credential_volume("reader", self.values["git"]["readerSecret"]),
            {"name": "scratch", "emptyDir": {"sizeLimit": "128Mi"}},
        ])

    def test_git_writer_is_separate_and_has_no_extra_api_access(self):
        default = render(self.values)
        self.values["git"]["writerSecret"] = "dashboard-writer"
        self.values["image"]["pullSecrets"] = ["read-registry"]
        resources = render(self.values)
        self.assertCountEqual([doc["kind"] for doc in resources], ["Deployment", "NetworkPolicy"])
        self.assertEqual(one(default, "NetworkPolicy"), one(resources, "NetworkPolicy"))
        pod = one(resources, "Deployment")["spec"]["template"]["spec"]
        self.assertEqual(pod["serviceAccountName"], RELEASE)
        self.assertEqual(pod["imagePullSecrets"], [{"name": "read-registry"}])
        self.assertIn(credential_volume("reader", self.values["git"]["readerSecret"]), pod["volumes"])
        self.assertIn(credential_volume("writer", "dashboard-writer"), pod["volumes"])
        self.assertIn({"name": "writer", "mountPath": "/var/run/chomage/writer", "readOnly": True},
                      container(resources)["volumeMounts"])
        self.assertNotIn("env", container(resources))
        self.assertNotIn("envFrom", container(resources))

    def test_requires_platform_references_and_reuses_runtime_identity(self):
        self.assertCountEqual(self.public, ["image", "resources"])
        self.assertCountEqual(self.public["image"], ["repository", "digest"])
        self.assertIn("schema", render(self.public, reject=True))
        for missing in ("binding", "git"):
            self.assertIn("schema", render({k: v for k, v in self.values.items() if k != missing}, reject=True))
        self.values["binding"] = "my-sync/my-source"
        resources = render(self.values, release="another-console")
        self.assertCountEqual([doc["kind"] for doc in resources], ["Deployment", "NetworkPolicy"])
        pod = one(resources, "Deployment")["spec"]["template"]
        self.assertEqual(pod["spec"]["serviceAccountName"], "another-console")
        self.assertEqual(pod["metadata"]["annotations"]["chomage.dev/kustomization"], "my-sync/my-source")

    def test_invalid_values_are_rejected_before_deployment(self):
        invalid = [
            ("image.digest", ""), ("image.digest", "sha256:abc"), ("image.digest", "sha256:" + "A" * 64),
            ("image.repository", "example.invalid/platform/dashboard:latest"),
            ("image.pullSecrets", ["bad name"]), ("git.readerSecret", ""),
            ("git.allowEdits", True), ("git.repository", "ssh://git@git.example.invalid/owner/repo"),
            ("git.writerSecret", self.values["git"]["readerSecret"]),
            ("git.writerSecret", "../other"), ("git.writerSecret", True),
            ("git.privateKey", "unsupported"), ("telemetry.enabled", True),
            ("binding", "missing"), ("binding", "a/b/c"), ("binding", "sync/*"),
            ("binding", "sync/name\n"), ("binding", "A/b"), ("binding", "a/" + "b" * 64),
            ("binding", "/name"), ("binding", "ns/"), ("env", {"CHOMAGE_ALLOW_EDITS": "true"}),
            ("resources.requests.cpu", "300m"), ("resources.limits.memory", "16Mi"),
            ("resources.requests.ephemeral-storage", "300Mi"), ("resources.limits.cpu", "0m"),
            ("scratchSize", "0Mi"), ("scratchSize", "512Mi"), ("service", {"type": "NodePort"}),
            ("serviceAccount.create", True), ("serviceAccountName", "other"), ("rbac.create", True),
        ]
        render({}, reject=True)
        for key, value in invalid:
            with self.subTest(key=key):
                values = copy.deepcopy(self.values)
                cursor = values
                *parents, field = key.split(".")
                for parent in parents:
                    cursor = cursor.setdefault(parent, {})
                cursor[field] = value
                error = render(values, reject=True)
                self.assertRegex(error, "schema|exceeds|must differ")

    def test_control_plane_requires_explicit_toleration(self):
        def pod():
            return one(render(self.values), "Deployment")["spec"]["template"]["spec"]
        self.assertNotIn("tolerations", pod())
        self.values["tolerateControlPlane"] = True
        self.assertEqual(pod()["tolerations"], [
            {"key": "node-role.kubernetes.io/control-plane", "operator": "Exists", "effect": "NoSchedule"}
        ])
        self.values["tolerateControlPlane"] = "true"
        self.assertIn("schema", render(self.values, reject=True))

    def test_application_selects_this_exact_package(self):
        chart = yaml.safe_load((CHART / "Chart.yaml").read_text())
        self.assertEqual(self.instance["apiVersion"], "chomage.dev/v1")
        self.assertEqual(self.instance["kind"], "RepositoryApplication")
        self.assertEqual(self.instance["spec"]["access"], "read")
        self.assertRegex(self.instance["spec"]["chartDigest"], "^sha256:[a-f0-9]{64}$")
        self.assertEqual(self.instance["metadata"]["name"], RELEASE)
        self.assertEqual(self.instance["spec"]["package"], chart["name"])
        self.assertEqual(self.instance["spec"]["version"], chart["version"])
        original = render(self.values)
        self.values["image"]["digest"] = "sha256:" + "c" * 64
        edited = render(self.values)
        self.assertNotEqual(container(original)["image"], container(edited)["image"])
        container(original)["image"] = container(edited)["image"]
        self.assertEqual(original, edited)


if __name__ == "__main__":
    unittest.main(verbosity=2)
