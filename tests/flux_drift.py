"""Explicit opt-in integration test for an approved, disposable HTTP canary.

Run from the private instance checkout. Only a public page string on the
existing ConfigMap can change. Let Flux repair it, never apply a manual fix.
"""
import argparse
import json
import os
import subprocess
import time
from pathlib import Path

import yaml


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bootstrap", required=True, type=Path)
    parser.add_argument("--approved-canary", required=True)
    args = parser.parse_args()
    cfg = yaml.safe_load(Path("chomage.yaml").read_text())
    target = args.approved_canary
    ns = cfg["gitops"]["workloadNamespace"]
    if target != "welcome":
        raise SystemExit("Only the named disposable welcome example may be used")
    inputs = Path("resources/services")
    if set(p.name for p in inputs.glob("*.yaml")) != {"kustomization.yaml", "welcome.yaml"}:
        raise SystemExit("Expected one disposable canary input")
    doc = yaml.safe_load((inputs / "welcome.yaml").read_text())
    service = doc.get("spec", {})
    if doc.get("metadata", {}).get("name") != target or service.get("kind") != "http":
        raise SystemExit("A single disposable HTTP service is required")
    trusted = cfg["cluster"]["trust"]["systemUID"]
    report = subprocess.run(
        [args.bootstrap.resolve(), "--plan", "--json"], capture_output=True, timeout=100
    )
    if report.returncode or not json.loads(report.stdout)["delivery"]["verified"]:
        raise SystemExit("Refusing to disturb an unverified delivery")
    profile = Path(os.environ["KUBECONFIG"])
    context = yaml.safe_load(profile.read_text())["current-context"]
    base = ["kubectl-1.37", "--kubeconfig", str(profile), "--context", context,
            "--request-timeout=10s"]

    def kube(*command):
        run = subprocess.run(base + list(command), capture_output=True, timeout=15)
        if run.returncode:
            raise SystemExit("Kubernetes operation failed, inspect the lab")
        return json.loads(run.stdout)

    def read():
        return kube("-n", ns, "get", "configmap", target, "-o", "json")

    if kube("get", "namespace", "kube-system", "-o", "json")["metadata"]["uid"] != trusted:
        raise SystemExit("Cluster identity mismatch")
    if kube("get", "namespace", ns, "-o", "json")["metadata"]["labels"]["chomage.dev/instance"] != trusted:
        raise SystemExit("Namespace ownership mismatch")
    before = read()
    labels = before["metadata"]["labels"]
    if (labels.get("app.kubernetes.io/managed-by") != "chomage" or
            labels.get("kustomize.toolkit.fluxcd.io/name") != "chomage" or
            labels.get("kustomize.toolkit.fluxcd.io/namespace") != cfg["gitops"]["syncNamespace"]):
        raise SystemExit("Canary ownership mismatch")
    original = before["data"]["message.txt"]
    if service["message"] != original:
        raise SystemExit("Unexpected canary page")
    mutation = "Controlled drift in a disposable HTTP test"
    patch = [
        {"op": "test", "path": "/metadata/resourceVersion",
         "value": before["metadata"]["resourceVersion"]},
        {"op": "test", "path": "/metadata/uid", "value": before["metadata"]["uid"]},
        {"op": "replace", "path": "/data/message.txt", "value": mutation},
    ]
    changed = kube("-n", ns, "patch", "configmap", target, "--type=json",
                   "--patch", json.dumps(patch), "-o", "json")
    if changed["data"]["message.txt"] != mutation:
        raise SystemExit("Drift not observed")
    start = time.monotonic()
    while time.monotonic() - start < 155:
        current = read()
        if current["metadata"]["uid"] != before["metadata"]["uid"]:
            raise SystemExit("The canary was replaced during the test")
        if current["data"] == before["data"]:
            print(json.dumps({"driftObserved": True, "sameObject": True,
                              "restoredByFluxSeconds": round(time.monotonic() - start, 1)}))
            return
        time.sleep(3)
    raise SystemExit("Flux has not repaired the approved canary within 155 seconds")


if __name__ == "__main__":
    main()
