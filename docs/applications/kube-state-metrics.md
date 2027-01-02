# kube-state-metrics

See which pods are waiting, where replicas are missing and what resources
containers request. This exporter reads Kubernetes object state.
[Metrics Server](metrics-server.md) measures recent CPU and memory usage.

## Install

The service account can list and watch all nodes, pods, persistent volume
claims (PVCs) and Deployments. This includes complete pod specifications.
The pod serves selected metrics across **all namespaces** on TCP 8080
without authentication. TCP 8081 serves exporter telemetry and
health checks. Restrict network access to both ports. Anyone who can
create pods in `chomage-kube-state-metrics` can use this service account.
A namespace filter in Prometheus only controls discovery of the exporter
itself.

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

## Check collection

Once the pod is ready it serves `/metrics` on TCP 8080. It works without
a collector or dashboard. To keep history, include `chomage-kube-state-metrics`
in [Metrics](metrics.md) pod discovery.

Query `up{job="kubernetes-pods",namespace="chomage-kube-state-metrics"}`
in Prometheus. A value of 1 means the scrape succeeded. A value of 0
means the scrape failed. If the target is missing, check the pod and
discovery scope. Look for `kube_node_status_condition` to confirm that
the exporter reports node state.

## Interpret the dashboard

For **Chomage → Kubernetes resources**, include both
`chomage-kube-state-metrics` (dashboard) and `chomage-metrics` (data source)
in [Grafana discovery](grafana/discovery.md). Without the
`chomage-prometheus` data source the dashboard cannot query history.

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
