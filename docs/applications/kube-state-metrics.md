# kube-state-metrics

See which pods are waiting, where replicas are missing and what resources
containers request. This exporter reads Kubernetes object state.
[Metrics Server](metrics-server.md) measures recent CPU and memory usage.

## Install

The service account can read all nodes, pods, PVCs and Deployments,
including complete pod specifications. The HTTP endpoint exposes selected
metrics across **all namespaces** to clients that can reach the Pod on
TCP 8080. Restrict access to the namespace and its consumers. A namespace
filter in Prometheus only controls discovery of the exporter itself.

The exported data includes pod and host IP addresses, init container
images and container IDs.

Run the helper once per cluster to declare the Package.

```sh
chomage add kube-state-metrics
```

For YAML, use the [official repository and chart digest](README.md#declare-a-package-in-yaml).

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata: {name: kube-state-metrics}
spec:
  repositoryRef: {name: official}
  chart: kube-state-metrics
  digest: "sha256:<64 hexadecimal characters>"
```

The default `spec.values.image` pins kube-state-metrics v2.21.0.
Use a SHA-256 digest for any replacement image.

## Interpret the dashboard

[Metrics](metrics.md) records history and [Grafana](grafana/README.md)
displays **Chomage → Kubernetes resources**. Include
`chomage-kube-state-metrics` in both discovery scopes if restricted.
The exporter works independently of these applications.

Select a namespace to compare pod phases, container restarts, deployment
availability and claim status. Node conditions always cover the cluster.
The last termination reason can remain OOMKilled after a successful restart.
Resource totals here include regular containers on objects still present
in the API, including completed pods. They exclude init containers.
For requests on scheduled Running and Pending pods, see
[Cluster overview](metrics.md#compare-usage-with-requests).

In Prometheus, `namespace` and `pod` identify the exporter.
`exported_namespace` and `exported_pod` identify the observed workload.
Removing the Package withdraws the dashboard, access grants and endpoint.
Its namespace remains and previous samples expire with Metrics retention.
