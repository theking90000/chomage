# Metrics

Run one standalone Prometheus per cluster to query historical measurements
from kubelets and annotated pods. Each node’s kubelet reports resource use
for workloads even when their pods publish no metrics.
[Metrics Server](metrics-server.md) independently supplies CPU and memory
measurements for autoscaling.

## Access and prerequisites

**Before installing or upgrading**, decide who may query cluster-wide
history. Anyone who can reach `prometheus.chomage-metrics.svc:9090` can
query it over HTTP without signing in. Restrict network access to trusted
clients and limit who can query the optional Grafana data source.

Prometheus can list and watch nodes and read kubelet
metrics for **all namespaces**. The `namespaces` setting limits only
annotated pod discovery and its permissions.

By default, Prometheus watches pods in every namespace. Its service
account can list and watch full pod objects in scope. Anyone who can
create pods there can publish metrics and consume monitoring resources.

On shared clusters, set `spec.values.namespaces` to a list of trusted namespaces
before publishing, for example `[apps, chomage-metrics]` if your
applications run in `apps`. Narrowing the list preserves [stored samples](#scope-and-history)
and leaves kubelet collection active across all namespaces.

The [FirewallPolicy](../resources/networking.chomage.dev/firewall-policy.md)
allows TCP 10250 on every node from pods labelled `app=prometheus` in
`chomage-metrics` and from all nodes labelled `kubernetes.io/os=linux`.
Flannel can replace a pod’s source address with its node’s address, so
**other traffic sharing a Linux node’s address also gets network access**.
The operator withdraws these rules above 256 distinct source addresses.

Prometheus uses its service account token and verifies the kubelet’s
[serving certificate](../resources/kubernetes.chomage.dev/kubernetes-configuration.md#kubelet-serving-certificates).
Network access alone grants no permission to read kubelet metrics.
Keep the operator running to maintain firewall rules and approve
certificate renewals.

## Before upgrading

Review these settings before [updating the existing Package](README.md#upgrade-or-roll-back).
If kubelets still use self-signed certificates, follow the serving
certificate upgrade steps linked above before relying on node metrics.

Set `storageClassName` before applying the new chart.
History in an old ephemeral volume is lost when the pod is replaced.
To continue using an existing PVC, keep `existingClaim`, leave `claimName`
empty and enter the existing class. The chart does not resize or change
the class of an externally managed claim.

Search your ConfigMaps and Grafana data sources for
the UID `chomage-prometheus` and name `Chomage Prometheus`. Older examples
used this UID in `prometheus-source`. If that declaration points to the
same server, remove it first and wait for its removal before upgrading
Metrics. Dependent panels can briefly lose data. If it points elsewhere,
give it a separate UID and update its dashboards first. After upgrading,
verify that each dashboard still queries its intended server.

## Install

Choose a filesystem StorageClass such as [local storage](storage/README.md).
Kubernetes schedules Prometheus where its volume can mount. The chart
requires no special node label. Enter the class name when prompted.
The CLI declares the Metrics Package and saves the name in
`spec.values.storageClassName`.
The chart creates a ReadWriteOnce PVC in `chomage-metrics` and mounts it
at `/prometheus`.

```sh
chomage add metrics
```

For YAML, use the [official repository and chart digest](README.md#declare-a-package-in-yaml).
Replace `local-ssd` with your StorageClass name.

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

The jobs `kubelet`, `kubelet-resource` and `cadvisor` collect selected
series every 30 seconds. More containers increase memory and storage use.
To check collection, run `up{job=~"kubelet|kubelet-resource|cadvisor"}`
in Prometheus. Expect a value of `1` for each job on each node.

A value of `0` means the last scrape failed. Check whether Prometheus
can reach TCP 10250 and verify the certificate for the node address.
A missing target produces no series. If a node becomes unreachable,
Prometheus can still serve stored samples and collect from other targets.

## View metrics in Grafana

Metrics publishes two ConfigMaps in `chomage-metrics`. Prometheus works
independently of [Grafana](grafana/README.md). When Grafana watches this
namespace, open **Dashboards → Chomage → Prometheus overview**. The
dashboard shows target availability, scrape duration, ingestion rate,
head series, resident memory and disk usage for TSDB blocks.

Open **Dashboards → Chomage → Workloads** to filter CPU, memory and
throttling by node, namespace, pod and container. Network traffic belongs
to the pod. Out-of-memory event counters and CPU quota metrics depend on the runtime.

In Explore, select **Chomage Prometheus** and run `up`. Other dashboards
can reference its stable UID `chomage-prometheus`. If you scope
[Grafana discovery](grafana/discovery.md), include `chomage-metrics`.
If you scope Prometheus scraping, include that namespace for Prometheus
self-monitoring.

Removing Metrics or excluding its ConfigMaps from discovery removes
the dashboards and their data source. Dashboards that use this source will
stop returning data.

## Publish a target

Put annotations on the pod template. This Deployment excerpt assumes
the `app` container serves metrics on TCP port 9808.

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
| `namespaces` | `[]` | Watch all namespaces. Supply a list of existing trusted namespaces to scope pod discovery and its RBAC. |
| `retentionTime` | `15d` | Maximum age of stored blocks |
| `retentionSize` | `2GB` | Size threshold for deleting old blocks. Leave extra room for the write-ahead log and active data. |
| `storageClassName` | Required | StorageClass to request for the PVC |
| `storageSize` | `5Gi` | Capacity to request, including room for active data and the write-ahead log |
| `claimName` | `<release>-data` | Override the generated PVC name |
| `existingClaim` | `""` | Mount an existing PVC in `chomage-metrics` instead of creating one |
| `image` | Prometheus v3.17.0 by digest | Server image |

The default release `metrics` uses `metrics-data`. Pod replacements reuse
the same claim. The filesystem must be writable by UID/GID 65534.
Changing the name selects different storage and does not migrate data.
To change the StorageClass, provision a new claim with a different name.

Removing the Package stops collection and deletes its FirewallPolicy.
Talos retains the grants until the operator removes them. Keep the operator
and target machines online during [cleanup](../resources/networking.chomage.dev/firewall-policy.md#withdrawal-and-replacement).

Helm keeps the namespace and the PVC. Delete the claim separately only
when its history is no longer needed.
