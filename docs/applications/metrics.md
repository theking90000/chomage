# Metrics

Run one standalone Prometheus per cluster to query historical measurements
from kubelets, API servers and annotated pods. The kubelet on each node
reports resource use even when the pods publish no metrics.
[Metrics Server](metrics-server.md) independently supplies CPU and memory
measurements for autoscaling.

## Install

**Before installing or upgrading**, restrict access to Prometheus and its
Grafana data source. Prometheus can list and watch nodes, read API server
metrics and collect kubelet metrics for **all namespaces**. The
`namespaces` setting limits only annotated pod discovery and its permissions.

Any client that can reach the Prometheus Pod on TCP 9090 can query it
without authentication. On shared clusters, restrict connections to trusted
clients with an enforced network policy. Include Grafana if it needs access.

If Grafana already has a data source named `Chomage Prometheus` or with
UID `chomage-prometheus`, resolve the conflict before publishing Metrics.
Removing a duplicate can interrupt dashboards that depend on it.

The [FirewallPolicy](../resources/networking.chomage.dev/firewall-policy.md)
allows TCP 10250 on every node from pods labelled `app=prometheus` in
`chomage-metrics` and from all nodes labelled `kubernetes.io/os=linux`.
Flannel can replace a pod’s source address with its node’s address, so
**other traffic sharing a Linux node’s address also gets network access**.
The operator withdraws these rules above 256 distinct source addresses.

Prometheus uses its service account token and verifies the kubelet’s
[serving certificate](../resources/kubernetes.chomage.dev/kubernetes-configuration.md#kubelet-serving-certificates).
Check that the operator manages firewall rules and that each kubelet
has a trusted certificate.

Choose a filesystem StorageClass such as [local storage](storage/README.md).
Kubernetes can place Prometheus on any eligible node that can mount the
volume. The firewall rules do not determine placement. Enter the class
name when prompted. The CLI saves it in `spec.values.storageClassName`.
The chart creates a ReadWriteOnce PVC in `chomage-metrics` and mounts it
at `/prometheus`.

```sh
chomage add metrics
```

For YAML, use the [official repository and chart digest](README.md#declare-a-package-in-yaml).

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: metrics
spec:
  repositoryRef: {name: official}
  chart: metrics
  digest: "sha256:<64 hexadecimal characters>"
  values:
    storageClassName: local-ssd
```

## View metrics in Grafana

From a trusted client inside the cluster, use
`http://prometheus.chomage-metrics.svc:9090` to query Prometheus directly.

Metrics publishes two ConfigMaps in `chomage-metrics`. When
[Grafana](grafana/README.md) watches this namespace, open **Dashboards → Chomage → Prometheus overview**. The
dashboard shows target availability, scrape duration, ingestion rate,
head series, resident memory and disk usage for TSDB blocks.

For Linux host details, install [Node Exporter](node-exporter.md).
For Kubernetes object state and declared resources, install
[kube-state-metrics](kube-state-metrics.md). Neither exporter is required
for the **Workloads** dashboard.

In Explore, select **Chomage Prometheus** and run `up`. Other dashboards
can reference its stable UID `chomage-prometheus`. If you scope
[Grafana discovery](grafana/discovery.md), include `chomage-metrics`.
If you scope Prometheus scraping, include that namespace for Prometheus
self-monitoring. A missing target produces no series. A failed scrape
reports `up = 0`.

Removing Metrics or excluding its ConfigMaps from discovery removes
the dashboards and their data source. Dashboards that use this source will
stop returning data.

## Collect workload history

In Grafana, open **Chomage → Workloads** to filter CPU, memory and
throttling by node, namespace, pod and container. Network traffic belongs
to the pod. OOM counters and CPU quota metrics depend on the runtime.
The jobs `kubelet`, `kubelet-resource` and `cadvisor` collect selected
series every 30 seconds. More containers increase memory and storage use.
To check collection, run `up{job=~"kubelet|kubelet-resource|cadvisor"}`
in Prometheus. Expect a value of `1` for each job on each node.

## Compare usage with requests

In Grafana, open **Chomage → Cluster overview** to compare whole-node usage
with the CPU and memory Kubernetes makes available to pods. Subtracting
requests from that capacity estimates how much remains on each node.
A cordoned node can have spare capacity and still reject new placements.

Open **Chomage → Container sizing** and select a namespace, pod and
container to compare usage with requests and limits. The rolling peak and
95th percentile use available samples from the preceding 24 hours. They
can miss brief spikes because they sample memory and average CPU usage
every five minutes.

If you see usage alone, check that [kube-state-metrics](kube-state-metrics.md)
is installed and that Metrics can discover pods in
`chomage-kube-state-metrics`. Missing requests or limits leave gaps.
A usage percentage requires a positive request.

Every 30 seconds, Prometheus records requests and limits for regular
containers in scheduled Running and Pending pods. It includes native
sidecars once Kubernetes reports their status. The estimates exclude
one-shot init containers, pod overhead and pod-level budgets. The
scheduler considers additional constraints when placing a pod.

## Storage capacity

**Volume capacity** shows usage for mounted
claims whose drivers supply kubelet volume statistics. A missing measurement
does not mean a volume is empty. [kube-state-metrics](kube-state-metrics.md)
adds the requested size. The 24-hour projection extends the trend from the
previous six hours. Changes in write rate or retention can invalidate it.

[Portable Storage](portable-storage/README.md#monitor-portable-volumes)
reports filesystem capacity at pool level. Include `chomage-portable` in
pod discovery for these panels. They cover all pools regardless of the PVC
filter. Pools can share a disk, so adding their free space can count it twice.

## Control plane

Prometheus has read access to the API server's
`/metrics` endpoint. **Control plane** shows request rates, latency,
kubelet activity and etcd latency as seen by the API servers. Prometheus
connects to each control-plane node's internal IP over TCP 6443 and checks
the serving certificate against `kubernetes.default.svc`.

The optional panels for scheduler queues, controller retries and etcd
database size need separate HTTPS metrics endpoints. The Package does
not expose Talos services or open their ports. Leave these panels empty
if the services listen only on loopback or lack a dedicated read-only
metrics identity. **Never supply an etcd administration key.**

For each reachable metrics service, provision a Secret in `chomage-metrics`
with `ca.crt` for server verification, `tls.crt` and `tls.key` for client
authentication. A missing Secret or key prevents Prometheus from starting.
Add the following under `spec.values`, replacing the address and Secret name.

```yaml
controlPlaneEndpoints:
  scheduler:
    targets: ["scheduler.example.org:10259"]
    secretName: scheduler-metrics
```

The supported entries are `scheduler`, `controllerManager` and `etcd`.
Each accepts a list of host and port pairs and one Secret name.
All targets must serve `/metrics`. Remove an entry before retiring its
Secret. In Grafana, check **Dedicated metrics endpoints** for a value
of 1 per target. If a target reports 0, check that Prometheus can reach
it and that the server certificate covers the configured host or IP.

## Publish a target

Put annotations on the pod template. This example advertises an application
that serves metrics on TCP port 9808.

```yaml
spec:
  template:
    metadata:
      annotations:
        prometheus.io/scrape: "true"
        prometheus.io/port: "9808"
    spec:
      containers:
        - name: app
          ports:
            - name: metrics
              containerPort: 9808
```

Prometheus adds the Pod's namespace, name and Kubernetes node name as
`namespace`, `pod` and `scrape_node` on every Pod scrape. [Node Exporter](node-exporter.md)
uses `scrape_node` to filter the Nodes dashboard. Upgrading from a version
without this label starts new time series. Earlier samples keep their
original labels until they expire.

Prometheus scrapes running pods every 30 seconds. The annotation must match
a declared TCP port on a regular container. The port name is optional.
Use `prometheus.io/path` to override `/metrics` and `prometheus.io/scheme`
to select `https` instead of `http`. Certificates must be trusted and valid
for the pod IP. Annotated pod scrapes send no Kubernetes credentials and
do not follow redirects. Removing the annotation stops endpoint scraping.
The kubelet continues to report resource use.

## Scope and history

Configure these fields under `Package.spec.values`.

| Field | Default | Effect |
| --- | --- | --- |
| `controlPlaneEndpoints` | `{}` | Additional [control plane](#control-plane) metrics targets with mutual TLS. |
| `namespaces` | `[]` | Watch all namespaces. Supply a list of existing trusted namespaces to scope pod discovery and its RBAC. |
| `retentionTime` | `15d` | Maximum age of stored blocks |
| `retentionSize` | `2GB` | Size threshold for deleting old blocks. Leave extra room for the write-ahead log and active data. |
| `storageClassName` | Required | StorageClass to request for the PVC |
| `storageSize` | `5Gi` | Capacity to request, including room for active data and the write-ahead log |
| `claimName` | `<release>-data` | Override the generated PVC name |
| `existingClaim` | `""` | Mount an existing PVC in `chomage-metrics` instead of creating one |
| `image` | Prometheus v3.17.0 by digest | Server image |

The service account can list and watch full pod objects in scope. Anyone
who can create pods there can publish metrics and consume monitoring
resources. Restrict the list on shared clusters.

The default release `metrics` uses `metrics-data`. Pod replacements reuse
the same claim. The filesystem must be writable by UID/GID 65534.
Changing the name selects different storage and does not migrate data.
To change the StorageClass, provision a new claim with a different name.

When upgrading, set `storageClassName` before applying the new chart.
History in an old ephemeral volume is lost when the pod is replaced.
To continue using an existing PVC, keep `existingClaim`, leave `claimName`
empty and enter the existing class. The chart does not resize or change
the class of an externally managed claim.

Removing the Package stops collection. Helm keeps the namespace and
the PVC. Delete the claim separately only when its history is no longer needed.
