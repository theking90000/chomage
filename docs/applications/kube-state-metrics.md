# kube-state-metrics

See which pods are waiting, where replicas are missing and what resources
containers request. This exporter reads Kubernetes object state.
[Metrics Server](metrics-server.md) measures recent CPU and memory usage.

The exporter serves current measurements on its own. Add [Metrics](metrics.md)
for history and [Grafana](grafana/README.md) to compare usage with
requests and limits.

## Access and exposure

**The exporter serves both HTTP ports without authentication.**
Even if you are the only user, any workload that can reach TCP 8080 can
read selected metrics for **all namespaces** at `/metrics`, including pod
names, pod and host IP addresses, container restart reasons, init
container images and container IDs. TCP 8081 serves exporter telemetry,
readiness checks and profiling data.

Grafana sign-in protects neither port nor [direct Prometheus queries](metrics.md#access-and-prerequisites).
The Package provides no network restrictions. Check that your cluster’s
network controls allow your collector to reach 8080 and the kubelet to
probe 8081 while blocking untrusted workloads on both ports.
Restricting which namespaces Prometheus watches only determines whether
it discovers the exporter. The exporter still reports cluster-wide state.

Restrict who can create pods in `chomage-kube-state-metrics`. They can
run pods as the exporter’s service account, which can list and watch
nodes, pods, persistent volume claims (PVCs) and Deployments across the
cluster. This grants access to complete objects, including pod specifications.

## Install

In your cluster repository, run the helper once to
[declare the Package](README.md#install-an-application).
The exporter requests 20m CPU and 64 MiB of memory on one Linux node.
It can run on a control-plane node.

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

The only supported Package value is `spec.values.image`. It pins
kube-state-metrics v2.21.0 by default.
Pin any replacement image by SHA-256 digest and trust it with the same
cluster-wide read access.

## Check collection

From a trusted client with access to the exporter pod, request
`GET /metrics` over HTTP on port 8080. Look for `kube_node_status_condition`
for each node. A successful readiness probe on port 8081 alone cannot
confirm that node data is current. If the exporter loses contact with
the Kubernetes API, it can still serve stale data.

[Metrics](metrics.md#scope-and-history) discovers the annotated pod and
scrapes it every 30 seconds. By default it watches all namespaces.
If you restrict `spec.values.namespaces`, include `chomage-kube-state-metrics`
alongside the namespaces you already watch.

In Prometheus, query `up{job="kubernetes-pods",namespace="chomage-kube-state-metrics"}`.
A value of `1` confirms a successful scrape. A `0` means the scrape failed.
If the target is missing, check whether the exporter pod is running and in scope.

The `namespace` and `pod` labels identify the exporter. Use
`exported_namespace` and `exported_pod` to select the observed workload.

## View dashboards in Grafana

Open **Dashboards → Chomage** in Grafana. This Package publishes
**Kubernetes resources**, **Cluster overview** and **Container sizing**.
[Grafana discovery](grafana/discovery.md) watches all namespaces by default.
If you restrict `spec.values.discoveryNamespaces`, include
`chomage-kube-state-metrics` for the dashboards and `chomage-metrics` for
the **Chomage Prometheus** data source. Without that source the dashboards
cannot query history.

In **Kubernetes resources**, select a namespace to compare pod phases,
container restarts, Deployment availability and claim status. Node
conditions always cover the cluster.
For example, if a Deployment requests three replicas and two are
available, the dashboard shows one unavailable replica. Extra replicas
during a rollout never produce a negative count.

The last termination reason can remain `OOMKilled` after a successful restart.
Resource totals here include regular containers on objects still present
in the API, including completed pods. They exclude init containers.

## Compare usage with requests

The comparisons use the [kubelet and cAdvisor measurements](metrics.md#collect-workload-history)
that Metrics collects from nodes. If only usage appears, [check the
exporter scrape](#check-collection). If usage is missing, check the
`kubelet-resource` and `cadvisor` jobs in Prometheus.

Open **Cluster overview** to estimate the CPU and memory left after
requests. For example, a node with four allocatable CPU cores and
three cores requested has one core left by this estimate. Actual node
usage includes system processes. A cordoned node can have spare capacity
and still reject new placements.

The dashboard matches requests and limits to scheduled
Running and Pending pods by pod UID. It counts regular containers
and adds native sidecars once Kubernetes reports their status.
The estimate excludes one-shot init containers, pod overhead and
pod-level budgets. If a node has no reported requests for a resource,
the corresponding estimate stays blank.

Open **Container sizing** and select a node, namespace, pod and container.
Compare measured usage with the request Kubernetes uses for placement
and the limit it enforces. A container using half a core with a request
of a quarter core shows 200% of its request. That alone does not mean
it has reached its limit. Missing requests or limits leave gaps and
percentages require a positive request. To verify the comparison, select
a running container with a known CPU request and check that its request
line matches the declaration.

The peak and 95th percentile use available history from the preceding
24 hours at five-minute intervals. CPU usage averages the preceding
five minutes when the counter has that history. For a new counter the
dashboard uses the two latest samples. Memory shows the working set.
These samples can miss brief spikes.

These graphs group usage by name and node. If a pod is recreated with
the same names on that node, the window can include both pods.

## Removal

Removing the Package withdraws all three dashboards, access grants and the endpoint.
Its namespace remains and previous samples expire with Metrics retention.
