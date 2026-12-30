# Metrics Server chart

See the [installation guide](../../docs/applications/metrics-server.md)
for cluster prerequisites, values and troubleshooting.

This chart packages the [upstream components](https://github.com/kubernetes-sigs/metrics-server/releases/tag/v0.9.2)
with a dedicated namespace, verified service TLS and a Chomage FirewallPolicy.
For updates, compare the release manifests and check the multi-platform digest
against the [Kubernetes promotion manifest](https://github.com/kubernetes/k8s.io/blob/main/registry.k8s.io/images/k8s-staging-metrics-server/images.yaml).
Update the chart appVersion, image and user guide together.

From this directory, run the following checks with Helm on PATH.

```sh
helm lint chart --strict
helm template metrics-server chart --namespace chomage-system
go test .
helm package chart --destination /tmp
```

Offline rendering generates a disposable TLS key. Avoid logging live
release manifests. CI publishes the chart to GHCR without building an image.
