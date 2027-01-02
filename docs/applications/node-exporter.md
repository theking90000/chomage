# Node Exporter

Use Node Exporter to see how much disk space a Linux machine has left,
how busy its CPUs are and how much traffic its network interfaces carry.
It serves current measurements at `/metrics` on each eligible node,
including control planes. It stores no history. Add [Metrics](metrics.md)
to record samples and [Grafana](grafana/README.md) to view the **Nodes**
dashboard.

## Host and network access

**Node Exporter serves metrics over HTTP without authentication.**
Any workload that can reach the node on TCP 9100 can read host information,
including device names and mount paths. This applies even if you are the
only user. Grafana sign-in protects neither this endpoint nor
[direct Prometheus queries](metrics.md#access-and-prerequisites).

**Restrict access to the host and the `chomage-node-exporter` namespace.**
The exporter uses the host network and reads the host filesystem, including
mounted volumes, as UID 65534. The namespace allows privileged workloads.
The container drops Linux capabilities and uses a recursively read-only mount.
Use a kernel and container runtime with recursive read-only mount support.
Mounts added later may require a new exporter Pod to become visible.

Reserve TCP 9100 on the primary address of each Linux node. Use Talos with the
default ingress action set to `block` and give the operator Talos API access
to apply the [FirewallPolicy](../resources/networking.chomage.dev/firewall-policy.md).

The policy allows Pods labelled `app: prometheus` in `chomage-metrics`
and the internal addresses of **all Linux nodes**. Flannel can replace a
Pod's source address with its node's address. Any traffic sharing one of
these addresses can reach the endpoint, including other workloads behind
the same translation. Only install it if you trust those sources.

## Install

Run the helper once per cluster to [declare the Package](README.md#install-an-application).
Once installed, the DaemonSet requests 10m CPU and 32 MiB of memory for
one pod per node labeled `kubernetes.io/os=linux`. It tolerates the
control-plane taint. Other scheduling restrictions still apply.

```sh
chomage add node-exporter
```

For YAML, use the [official repository and chart digest](README.md#declare-a-package-in-yaml).

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata: {name: node-exporter}
spec:
  repositoryRef: {name: official}
  chart: node-exporter
  digest: "sha256:<64 hexadecimal characters>"
```

The default `spec.values.image` pins Node Exporter v1.13.1. Supply an
image with a SHA-256 digest to override it. Only use an image you
trust with read access to the host.

## View node history

[Metrics](metrics.md#publish-a-target) discovers the annotated exporter
pods and scrapes them every 30 seconds, independently of kubelet metrics.
[Grafana](grafana/discovery.md) discovers the dashboard and its data
source. Both applications watch all namespaces by default. If you limit
discovery, include these namespaces alongside the ones you already use.

| Package | Setting | Namespaces to include |
| --- | --- | --- |
| Metrics | `spec.values.namespaces` | `chomage-node-exporter` |
| Grafana | `spec.values.discoveryNamespaces` | `chomage-node-exporter` for Nodes and `chomage-metrics` for Chomage Prometheus |

In Prometheus or in Grafana Explore with **Chomage Prometheus** selected,
query `up{namespace="chomage-node-exporter",job="kubernetes-pods"}`.
Expect `1` for each eligible node. A `0` means the scrape failed. Check
the listener and the node’s [firewall rule](../resources/networking.chomage.dev/firewall-policy.md#apply-and-verify).
If a target is missing, check that its pod is running and in scope.

Open **Dashboards → Chomage → Nodes** and choose a machine. The node
filter needs the `scrape_node` label that Metrics adds to pod targets.
If collection stops, the exporter still serves current readings while
it runs. Metrics keeps earlier samples until they expire.

## Removal

Removing the Package stops new measurements and withdraws the dashboard
and firewall policy. Keep the nodes reachable until the operator removes
the firewall grants. Removing Node Exporter leaves stored samples in Metrics.
The privileged namespace remains. Restrict its use even after removal.
