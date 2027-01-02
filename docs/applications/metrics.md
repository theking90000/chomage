# Metrics

Run one standalone Prometheus per cluster to query historical measurements
from annotated pods. Applications can announce endpoints before or after
installation. Discovery follows pod changes through the Kubernetes API.
[Metrics Server](metrics-server.md) independently supplies CPU and memory
measurements for autoscaling.

## Install

Choose a filesystem StorageClass such as [local storage](storage/README.md).
Enter its name when prompted. The CLI saves it in `spec.values.storageClassName`.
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

## Collect workload history

Choose cluster metrics in `chomage add metrics`, or set
`spec.values.clusterMetrics: true` on the Metrics Package. This grants
Prometheus access to node metadata and kubelet metrics for **all namespaces**,
even when `namespaces` restricts annotated pods. Limit access to Prometheus
and its Grafana data source accordingly.

Before enabling it, check that the Prometheus volume can attach to a
control-plane node. To choose another set of trusted nodes, give them a
common label and set the following fields under `spec.values`.

```yaml
clusterMetrics: true
scraperNodeSelector:
  scraper: "true"
```

The same selector controls placement and the [FirewallPolicy](../resources/networking.chomage.dev/firewall-policy.md)
for TCP 10250. The policy also allows the Prometheus Pod. With masquerading,
other traffic from a selected node can share its network access. The
kubelet still requires authentication and a trusted
[serving certificate](../resources/kubernetes.chomage.dev/kubernetes-configuration.md#kubelet-serving-certificates).

In Grafana, open **Chomage → Workloads** to filter CPU, memory and
throttling by node, namespace, pod and container. Network traffic belongs
to the pod. OOM counters and CPU quota metrics depend on the runtime.
The jobs `kubelet`, `kubelet-resource` and `cadvisor` collect selected
series every 30 seconds. More containers increase memory and storage use.
Turning collection off removes the dashboard and stops new samples.
Existing samples expire with retention.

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

## View metrics in Grafana

**Before upgrading**, search your ConfigMaps and Grafana data sources for
the UID `chomage-prometheus` and name `Chomage Prometheus`. Older examples
used this UID in `prometheus-source`. If that declaration points to the
same server, remove it first and wait for its removal before upgrading
Metrics. Dependent panels can briefly lose data. If it points elsewhere,
give it a separate UID and update its dashboards first. After upgrading,
verify that each dashboard still queries its intended server.

Metrics publishes two ConfigMaps in `chomage-metrics`. Prometheus works
independently of [Grafana](grafana/README.md). When Grafana watches this
namespace, open **Dashboards → Chomage → Prometheus overview**. The
dashboard shows target availability, scrape duration, ingestion rate,
head series, resident memory and disk usage for TSDB blocks.

In Explore, select **Chomage Prometheus** and run `up`. Other dashboards
can reference its stable UID `chomage-prometheus`. If you scope
[Grafana discovery](grafana/discovery.md), include `chomage-metrics`.
If you scope Prometheus scraping, include that namespace for Prometheus
self-monitoring. A missing target produces no series. A failed scrape
reports `up = 0`.

Removing Metrics or excluding its ConfigMaps from discovery removes
the dashboards and their data source. Dashboards that use this source will
stop returning data.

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

Set the optional `prometheus.io/node-label: "true"` annotation to include the
node name as `scrape_node` on these series. [Node Exporter](node-exporter.md)
uses this label for its node selector.

Prometheus scrapes running pods every 30 seconds. The annotation must match
a declared TCP port on a regular container. The port name is optional.
Use `prometheus.io/path` to override `/metrics` and `prometheus.io/scheme`
to select `https` instead of `http`. Certificates must be trusted and valid
for the pod IP. Annotated pod scrapes send no Kubernetes credentials and do not follow
redirects. Remove the scrape annotation to stop collection.

## Scope and history

Configure these fields under `Package.spec.values`.

| Field | Default | Effect |
| --- | --- | --- |
| `clusterMetrics` | `false` | Collect cluster-wide kubelet metrics and publish Workloads. |
| `scraperNodeSelector` | `{}` | With cluster metrics enabled, an empty map selects control-plane nodes. A nonempty map replaces that selector. |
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
