"""Offline contract checks for the dashboard chart and its native Flux example."""

import copy
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[1]
CHART = ROOT / "chart"
EXAMPLE = ROOT / "examples"
RELEASE = "chomage-dashboard"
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


def render(values, reject=False):
    result = run("helm", "template", RELEASE, CHART, "--namespace", NAMESPACE,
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


def environment(resources):
    return {entry["name"]: entry["value"] for entry in container(resources)["env"]}


class DashboardChart(unittest.TestCase):
    def setUp(self):
        self.values = yaml.safe_load((EXAMPLE / "values.yaml").read_text())

    def test_packaged_chart_keeps_validation_and_templates(self):
        with tempfile.TemporaryDirectory(dir=ROOT / "chart-tests") as temp:
            run("helm", "package", CHART, "--destination", temp)
            [archive] = Path(temp).glob("chomage-dashboard-*.tgz")
            command = ("helm", "template", RELEASE, archive, "--namespace", NAMESPACE,
                       "--kube-version", VERSION, "-f", "-")
            packaged = run(*command, values=self.values)
            self.assertEqual(list(yaml.safe_load_all(packaged)), render(self.values))
            self.values["image"]["digest"] = "untagged"
            self.assertIn("schema", run(*command, values=self.values, reject=True))

    def test_strict_lint_and_default_access(self):
        run("helm", "lint", CHART, "--strict", "--kube-version", VERSION, "-f", EXAMPLE / "values.yaml")
        # Omit optional example values to exercise the chart defaults.
        self.values.pop("telemetry")
        self.values["git"].pop("allowEdits")
        resources = render(self.values)
        self.assertCountEqual([doc["kind"] for doc in resources], ["Deployment", "NetworkPolicy", "ServiceAccount"])
        for doc in resources:
            self.assertEqual(doc["metadata"]["namespace"], NAMESPACE)
            self.assertEqual(doc["metadata"]["name"], RELEASE)
        sa = one(resources, "ServiceAccount")
        self.assertFalse(sa["automountServiceAccountToken"])
        spec = one(resources, "Deployment")["spec"]
        self.assertEqual(spec["replicas"], 1)
        self.assertEqual(spec["strategy"]["type"], "Recreate")
        policy = one(resources, "NetworkPolicy")["spec"]
        self.assertEqual(policy["podSelector"], spec["selector"])
        self.assertEqual(policy["policyTypes"], ["Ingress"])
        self.assertEqual(policy["ingress"], [])
        pod = spec["template"]["spec"]
        self.assertFalse(pod["automountServiceAccountToken"])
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
        self.assertEqual(environment(resources), {
            "CHOMAGE_REPOSITORY": self.values["git"]["repository"],
            "CHOMAGE_GIT_DIR": "/var/run/chomage/git",
            "CHOMAGE_ALLOW_EDITS": "false", "CHOMAGE_OBSERVE": "false",
        })
        self.assertEqual(app["volumeMounts"], [
            {"name": "git", "mountPath": "/var/run/chomage/git", "readOnly": True},
            {"name": "scratch", "mountPath": "/tmp"},
        ])
        self.assertEqual(pod["volumes"], [
            {"name": "git", "projected": {"defaultMode": 0o440, "sources": [{"secret": {
                "name": self.values["git"]["existingSecret"], "optional": False,
                "items": [{"key": k, "path": k} for k in ("identity", "known_hosts")],
            }}]}},
            {"name": "scratch", "emptyDir": {"sizeLimit": "128Mi"}},
        ])

    def test_git_writer_is_independent_of_api_access(self):
        self.values["git"]["allowEdits"] = True
        self.values["image"]["pullSecrets"] = ["read-registry"]
        resources = render(self.values)
        self.assertEqual(environment(resources)["CHOMAGE_ALLOW_EDITS"], "true")
        pod = one(resources, "Deployment")["spec"]["template"]["spec"]
        self.assertEqual(pod["imagePullSecrets"], [{"name": "read-registry"}])
        self.assertFalse(pod["automountServiceAccountToken"])
        self.assertFalse(documents(resources, "Role"))

    def test_telemetry_rbac(self):
        t = self.values["telemetry"]
        t.update(enabled=True, fluxName="my-source")
        expected = {
            t["syncNamespace"]: [
                {"apiGroups": ["source.toolkit.fluxcd.io"], "resources": ["gitrepositories"],
                 "verbs": ["get"], "resourceNames": [t["fluxName"]]},
                {"apiGroups": ["kustomize.toolkit.fluxcd.io"], "resources": ["kustomizations"],
                 "verbs": ["get"], "resourceNames": [t["fluxName"]]},
            ],
            t["workloadNamespace"]: [
                {"apiGroups": ["apps"], "resources": ["deployments", "daemonsets", "statefulsets"],
                 "verbs": ["get", "list"]},
            ],
        }
        for include_releases in (False, True):
            with self.subTest(include_releases=include_releases):
                if include_releases:
                    t["includeHelmReleases"] = True
                    expected[t["workloadNamespace"]].append({
                        "apiGroups": ["helm.toolkit.fluxcd.io"], "resources": ["helmreleases"], "verbs": ["get", "list"],
                    })
                resources = render(self.values)
                self.assertCountEqual([r["kind"] for r in resources], [
                    "NetworkPolicy", "ServiceAccount", "Deployment", "Role", "Role", "RoleBinding", "RoleBinding",
                ])
                pod = one(resources, "Deployment")["spec"]["template"]["spec"]
                self.assertTrue(pod["automountServiceAccountToken"])
                env = environment(resources)
                self.assertEqual(env["CHOMAGE_OBSERVE"], "true")
                self.assertEqual(env["CHOMAGE_ALLOW_EDITS"], "false")
                self.assertEqual(env["CHOMAGE_SYNC_NAMESPACE"], t["syncNamespace"])
                self.assertEqual(env["CHOMAGE_WORKLOAD_NAMESPACE"], t["workloadNamespace"])
                self.assertEqual(env["CHOMAGE_FLUX_NAME"], t["fluxName"])
                roles = {r["metadata"]["namespace"]: r for r in documents(resources, "Role")}
                self.assertEqual({ns: r["rules"] for ns, r in roles.items()}, expected)
                bindings = documents(resources, "RoleBinding")
                self.assertCountEqual([r["metadata"]["namespace"] for r in bindings], expected)
                for binding in bindings:
                    role = roles[binding["metadata"]["namespace"]]
                    self.assertEqual(binding["roleRef"], {
                        "kind": "Role", "name": role["metadata"]["name"], "apiGroup": "rbac.authorization.k8s.io",
                    })
                    self.assertEqual(binding["subjects"], [
                        {"kind": "ServiceAccount", "name": RELEASE, "namespace": NAMESPACE},
                    ])

    def test_externally_managed_reader(self):
        self.values["telemetry"].update(enabled=True, createRBAC=False)
        resources = render(self.values)
        self.assertTrue(one(resources, "Deployment")["spec"]["template"]["spec"]["automountServiceAccountToken"])
        self.assertFalse(documents(resources, "Role"))
        self.assertFalse(documents(resources, "RoleBinding"))

    def test_invalid_values_are_rejected_before_deployment(self):
        invalid = [
            ("image.digest", ""), ("image.digest", "sha256:abc"), ("image.digest", "sha256:" + "A" * 64),
            ("image.repository", "example.invalid/platform/dashboard:latest"),
            ("image.pullSecrets", ["bad name"]), ("git.existingSecret", ""),
            ("git.allowEdits", "true"), ("git.repository", "https://git.example.invalid/owner/repo"),
            ("git.repository", "ssh://git@git.example.invalid/owner/../repo.git"),
            ("git.repository", "ssh://git@git.example.invalid/owner/repo.git?key=oops"),
            ("git.privateKey", "unsupported"), ("telemetry.syncNamespace", ""),
            ("telemetry.workloadNamespace", "bad ns"), ("telemetry.fluxName", "*"),
            ("telemetry.enabled", "true"), ("telemetry.clusterWide", True),
            ("resources.requests.cpu", "300m"), ("resources.limits.memory", "16Mi"),
            ("resources.requests.ephemeral-storage", "300Mi"), ("resources.limits.cpu", "0m"),
            ("scratchSize", "0Mi"), ("scratchSize", "512Mi"), ("service", {"type": "NodePort"}),
        ]
        render({}, reject=True)
        for key, value in invalid:
            with self.subTest(key=key):
                values = copy.deepcopy(self.values)
                values["telemetry"]["enabled"] = True
                cursor = values
                *parents, field = key.split(".")
                for parent in parents:
                    cursor = cursor.setdefault(parent, {})
                cursor[field] = value
                error = render(values, reject=True)
                self.assertRegex(error, "schema|exceeds")

    def check_flux(self, directory):
        result = run("kubectl-1.37", "kustomize", directory)
        resources = list(yaml.safe_load_all(result))
        self.assertCountEqual([doc["kind"] for doc in resources], ["ConfigMap", "HelmRelease", "OCIRepository"])
        for doc in resources:
            self.assertEqual(doc["metadata"]["namespace"], RELEASE)
        source = one(resources, "OCIRepository")
        self.assertEqual(source["apiVersion"], "source.toolkit.fluxcd.io/v1")
        self.assertRegex(source["spec"]["url"], r"^oci://[a-z0-9.-]+/.+/chomage-dashboard$")
        self.assertEqual(set(source["spec"]["ref"]), {"digest"})
        self.assertRegex(source["spec"]["ref"]["digest"], r"^sha256:[a-f0-9]{64}$")
        self.assertEqual(source["spec"]["layerSelector"], {
            "mediaType": "application/vnd.cncf.helm.chart.content.v1.tar+gzip", "operation": "copy",
        })
        release = one(resources, "HelmRelease")
        self.assertEqual(release["apiVersion"], "helm.toolkit.fluxcd.io/v2")
        spec = release["spec"]
        self.assertEqual(spec["serviceAccountName"], RELEASE + "-installer")
        self.assertEqual(spec["chartRef"], {"kind": "OCIRepository", "name": source["metadata"]["name"]})
        self.assertNotIn("values", spec)
        config = one(resources, "ConfigMap")
        name = config["metadata"]["name"]
        self.assertRegex(name, r"^chomage-dashboard-values-[a-z0-9]{10}$")
        self.assertEqual(spec["valuesFrom"], [{"kind": "ConfigMap", "name": name, "valuesKey": "values.yaml"}])
        self.assertEqual(config["data"], {"values.yaml": (directory / "values.yaml").read_text()})
        values = yaml.safe_load(config["data"]["values.yaml"])
        self.assertNotEqual(values["image"]["digest"], source["spec"]["ref"]["digest"])
        deployment = render(values)
        self.assertTrue(container(deployment)["image"].endswith("@" + values["image"]["digest"]))
        return name

    def test_kustomize_rewrites_values_reference_when_input_changes(self):
        first = self.check_flux(EXAMPLE)
        self.assertEqual(first, self.check_flux(EXAMPLE))
        with tempfile.TemporaryDirectory(dir=ROOT / "chart-tests") as temp:
            edited = Path(temp) / "edited"
            shutil.copytree(EXAMPLE, edited)
            self.values["image"]["digest"] = "sha256:" + "c" * 64
            (edited / "values.yaml").write_text(yaml.safe_dump(self.values))
            self.assertNotEqual(first, self.check_flux(edited))


if __name__ == "__main__":
    unittest.main(verbosity=2)
