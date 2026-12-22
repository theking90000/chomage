"""Offline checks for the packaged HTTP chart and its Application example."""

import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[1]
APP = yaml.safe_load((ROOT / "examples/welcome.yaml").read_text())
PIN = "docker.io/library/busybox@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028"


def helm(*args, values=None, reject=False):
    result = subprocess.run(
        ["helm", *args], env={**os.environ, "KUBECONFIG": os.devnull},
        input=yaml.safe_dump(values) if values is not None else "", text=True, capture_output=True,
    )
    if bool(result.returncode) != reject:
        raise AssertionError(result.stderr or result.stdout)
    return result.stdout


class HTTPChart(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(temp.cleanup)
        spec = APP["spec"]
        helm("lint", ROOT / "chart", "--strict", "-f", "-", values=spec["values"])
        helm("package", ROOT / "chart", "--destination", temp.name)
        chart = Path(spec["package"]["name"]).name
        cls.archive = Path(temp.name) / f'{chart}-{spec["version"]}.tgz'

    def render(self, reject=False, **override):
        values = {**APP["spec"]["values"], **override}
        result = helm("template", APP["metadata"]["name"], self.archive,
                      "--namespace", "workloads", "-f", "-", values=values, reject=reject)
        return {r["kind"]: r for r in yaml.safe_load_all(result)}

    def test_isolated_endpoint(self):
        self.assertEqual((APP["apiVersion"], APP["kind"]), ("chomage.dev/v1", "Application"))
        self.assertEqual(APP["spec"]["package"], {"registry": "chomage", "name": "charts/http"})
        objects = self.render()
        self.assertEqual(set(objects), {"Deployment", "Service", "ConfigMap"})
        for obj in objects.values():
            self.assertEqual(obj["metadata"]["name"], APP["metadata"]["name"])
            self.assertEqual(obj["metadata"]["namespace"], "workloads")
        dep, service = objects["Deployment"]["spec"], objects["Service"]["spec"]
        labels = dep["template"]["metadata"]["labels"]
        self.assertEqual(service, {"type": "ClusterIP", "selector": labels,
                                   "ports": [{"name": "http", "port": 80, "targetPort": "http"}]})
        self.assertEqual(dep["selector"]["matchLabels"], labels)
        self.assertEqual(dep["replicas"], 1)
        pod = dep["template"]["spec"]
        self.assertFalse(pod["automountServiceAccountToken"])
        for key in ("hostNetwork", "hostPID", "hostIPC", "nodeSelector", "tolerations", "initContainers"):
            self.assertNotIn(key, pod)
        self.assertEqual(pod["volumes"], [{"name": "message", "configMap": {"name": APP["metadata"]["name"]}}])
        self.assertEqual(pod["securityContext"], {"runAsNonRoot": True, "runAsUser": 65532,
                         "runAsGroup": 65532, "seccompProfile": {"type": "RuntimeDefault"}})
        [container] = pod["containers"]
        self.assertEqual(container["image"], PIN)
        self.assertEqual(container["ports"], [{"name": "http", "containerPort": 8080}])
        self.assertEqual(container["resources"]["requests"], {"cpu": "5m", "memory": "16Mi"})
        self.assertEqual(container["securityContext"], {"allowPrivilegeEscalation": False,
                         "readOnlyRootFilesystem": True, "capabilities": {"drop": ["ALL"]}})
        self.assertEqual(container["volumeMounts"], [{"name": "message", "mountPath": "/www", "readOnly": True}])
        self.assertEqual(objects["ConfigMap"]["data"], {"message.txt": APP["spec"]["values"]["message"]})

    def test_message_is_literal_and_placement_is_explicit(self):
        value = 'A "quote" and {{ .Release.Name }} stay literal.'
        original = self.render()
        edited = self.render(message=value)
        original["ConfigMap"]["data"]["message.txt"] = value
        self.assertEqual(edited, original)
        pod = self.render(machine="beacon", tolerateControlPlane=True)["Deployment"]["spec"]["template"]["spec"]
        self.assertEqual(pod["nodeSelector"], {"kubernetes.io/hostname": "beacon"})
        self.assertEqual(pod["tolerations"], [{"key": "node-role.kubernetes.io/control-plane",
                         "operator": "Exists", "effect": "NoSchedule"}])

    def test_message_controller(self):
        registry, app = yaml.safe_load_all((ROOT / "examples/controller.yaml").read_text())
        spec = app["spec"]
        self.assertEqual(spec["namespace"], "isolated")
        self.assertEqual(spec["package"]["registry"], registry["metadata"]["name"])
        self.assertEqual(spec["version"], APP["spec"]["version"])
        objects = self.render(**spec["values"])
        self.assertEqual(set(objects), {"Deployment", "Service", "ConfigMap"})
        definition = yaml.safe_load(helm("show", "crds", self.archive))
        message = yaml.safe_load((ROOT / "examples/hello.yaml").read_text())
        self.assertEqual(definition["spec"]["names"]["kind"], message["kind"])
        self.assertEqual(definition["spec"]["group"] + "/" + definition["spec"]["versions"][0]["name"],
                         message["apiVersion"])
        script = objects["ConfigMap"]["data"]["controller.cjs"]
        self.assertEqual(script, (ROOT / "chart/controller.cjs").read_text())
        pod = objects["Deployment"]["spec"]["template"]["spec"]
        self.assertFalse(pod["automountServiceAccountToken"])
        [container] = pod["containers"]
        self.assertRegex(container["image"], r"^docker.io/library/node:.+@sha256:[0-9a-f]{64}$")
        self.assertEqual(container["command"], ["node", "/www/controller.cjs"])
        self.assertEqual(container["readinessProbe"]["httpGet"]["path"], "/message.txt")
        self.assertTrue(container["volumeMounts"][1]["readOnly"])
        token, ca = pod["volumes"][1]["projected"]["sources"]
        self.assertEqual(token["serviceAccountToken"], {"path": "token", "expirationSeconds": 3600})
        self.assertEqual(ca["configMap"]["name"], "kube-root-ca.crt")
        subprocess.run(["node", ROOT / "chart-tests/controller.test.cjs"], check=True)

    def test_invalid_values(self):
        for body in ["", " ", "two\nlines", "a" * 201, "é" * 101, 42, False]:
            with self.subTest(message=body):
                self.render(reject=True, message=body)
        for override in [{"machine": "../node"}, {"machine": "A"}, {"machine": ""},
                         {"serveMessages": "true"}, {"tolerateControlPlane": "true"}, {"service": "NodePort"},
                         {"image": "untrusted:latest"}, {"privileged": True}]:
            with self.subTest(values=override):
                self.render(reject=True, **override)


if __name__ == "__main__":
    unittest.main(verbosity=2)
