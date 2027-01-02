# Node Exporter

Track CPU, memory, uptime, disks and traffic on Linux nodes. Node Exporter
runs one Pod per eligible node, including control planes. It serves current
measurements over HTTP. [Metrics](metrics.md) stores history and
[Grafana](grafana/README.md) displays the **Nodes** dashboard.

## Before installation

**Restrict access to the host and the `chomage-node-exporter` namespace.**
The exporter uses the host network and reads the host filesystem, including
mounted volumes, as UID 65534. The namespace allows privileged workloads.
The container drops Linux capabilities and uses a recursively read-only mount.
Use a kernel and container runtime with recursive read-only mount support.
Mounts added later may require a new exporter Pod to become visible.

Reserve TCP 9100 on the node's primary address. The endpoint exposes host
information without authentication. Protect it with the Talos firewall.
The [FirewallPolicy](../resources/networking.chomage.dev/firewall-policy.md)
allows Prometheus Pods in `chomage-metrics` and control-plane node addresses
to reach this port. Other traffic sharing a permitted address can also
reach it. If Prometheus runs on workers behind masquerading, set
`spec.values.scraperNodeSelector` to a map of labels matching those trusted
nodes. A nonempty map replaces the default control-plane selector.
This setting only changes firewall access.

## Install

Run the helper once per cluster to declare the Package.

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
image with a SHA-256 digest to override it.

## View node history

Use a Metrics version that supports `prometheus.io/node-label`. Include
`chomage-node-exporter` in both discovery scopes if restricted. In Grafana,
open **Chomage → Nodes** and choose a node. Each successful scrape has
`up{namespace="chomage-node-exporter",job="kubernetes-pods"} = 1`.
Host collection works independently of kubelet scraping.

Removing the Package stops new measurements and withdraws the dashboard
and firewall policy. The privileged namespace remains. Restrict its use
even after removal.
