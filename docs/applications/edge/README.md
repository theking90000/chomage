# Edge

An [Edge](edge.md) names a group of Kubernetes
nodes and tracks one address per member. You can use the same node in
different groups, including LAN and WireGuard networks. Edge observes local
addresses only. It never opens ports, changes the host network, publishes
DNS records or tests reachability.

## Installation

```sh
chomage add edge
```

Use the [official repository and chart digest](../README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: edge
spec:
  repositoryRef: {name: official}
  chart: edge
  digest: "sha256:<64 hexadecimal characters>"
```

## Group addresses

Run `chomage add edge` again to define a group, or declare its members in Git. For example, the office network uses the IPv4 address of one interface in Paris and an address in a specific subnet in Berlin.

```yaml
apiVersion: edge.chomage.dev/v1
kind: Edge
metadata:
  name: office
spec:
  members:
    - machine: paris
      interface: uplink0
      family: IPv4
    - machine: berlin
      subnet: 192.168.10.0/24
```

These addresses can be private. A machine behind a home router usually sees its LAN address. Edge cannot discover the router's public IPv4 address from that interface. For a fixed public address use a [direct record](../dns/README.md#publish-a-fixed-address).

Each selector must identify exactly one eligible address on that machine. A [DNSBinding](../dns/dns-binding.md) can publish those addresses together. [Ingress](../ingress/README.md) can serve routes on them. Both depend on fresh observations.

## Trust and removal

Restrict access to the privileged `chomage-edge` namespace. Its workloads have access to host networking and can report addresses for other members. Removing a member withdraws it after synchronization. Remove groups before uninstalling Edge. Uninstalling deletes the dedicated namespace.
