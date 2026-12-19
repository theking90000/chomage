# Network

A Network declares a private IPv4 subnet outside the pod and service ranges. The following resources refer to the [Machine example](machine.md#new-machine) and a cluster named `workshop`.

```yaml
apiVersion: chomage.dev/v1
kind: Network
metadata: {name: backbone}
spec:
  subnet: 10.68.0.0/24
```

## NetworkMember

`chomage create networkmember` creates the member and a distinct encrypted WireGuard Key in a single diff. For handwritten YAML, reference an existing unused WireGuard Key. Choose a fixed private host address. Bootstrap reserves the last usable address for the workstation recovery peer, e.g. `10.68.0.254`.

```yaml
apiVersion: chomage.dev/v1
kind: NetworkMember
metadata: {name: beacon-backbone}
spec:
  network: backbone
  machine: beacon
  address: 10.68.0.1
  endpoint: 192.0.2.10:51820
  key: beacon-backbone-wireguard
  relay: true
```

`endpoint` identifies an inbound public WireGuard UDP socket. Omit it for an outbound member. `relay` defaults to false. Omit `machine` to declare an external peer. A Machine may join separate networks independently.

The current bootstrap path needs one management network, a reachable control plane and one address per cluster machine. Workers initiate outbound connections. Forwarding between workers requires explicit relay permission. Multiple endpoints, independent relays and external peers on the management network currently stop bootstrap before any infrastructure change. The CLI never falls back to public admin APIs.

## ClusterMember

```yaml
apiVersion: chomage.dev/v1
kind: ClusterMember
metadata: {name: beacon-workshop}
spec:
  cluster: workshop
  machine: beacon
  role: controlplane
```

Use `worker` for a worker. A standalone Machine can be declared before deciding whether it will join the cluster. Each machine can have one cluster role.
