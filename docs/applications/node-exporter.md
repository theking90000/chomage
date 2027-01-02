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

Reserve TCP 9100 on the primary address of each Linux node. The endpoint
exposes host information **without authentication**. Use Talos with the
default ingress action set to `block` and give the operator Talos API access
to apply the [FirewallPolicy](../resources/networking.chomage.dev/firewall-policy.md).

The policy allows Pods labelled `app: prometheus` in `chomage-metrics`
and the internal addresses of **all Linux nodes**. Flannel can replace a
Pod's source address with its node's address. Any traffic sharing one of
these addresses can reach the endpoint, including other workloads behind
the same translation. Only install it if you trust those sources.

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

Host collection works independently of kubelet scraping.
[Metrics](metrics.md#publish-a-target) adds the node name as `scrape_node`
to each Pod scrape. If you limit discovery, include `chomage-node-exporter` in
Metrics `spec.values.namespaces`. In [Grafana](grafana/discovery.md), include
both `chomage-node-exporter` and `chomage-metrics` in
`spec.values.discoveryNamespaces` for the dashboard and its data source.

In Grafana Explore, select **Chomage Prometheus** and query
`up{namespace="chomage-node-exporter",job="kubernetes-pods"}`. Look for
a value of `1` for each expected `scrape_node`. A value of `0` means the
scrape failed. Check the listener and the node's firewall rule. Open
**Chomage → Nodes** and choose a node.

Removing the Package stops new measurements and withdraws the dashboard
and firewall policy. Keep the nodes reachable until the operator removes
the firewall grants. Stored samples expire with Metrics retention.
The privileged namespace remains. Restrict its use even after removal.
