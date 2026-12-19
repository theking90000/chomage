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

The current bootstrap path needs one management network, a reachable control plane and one address per cluster machine. Workers initiate outbound connections. Forwarding between workers requires explicit relay permission. Multiple endpoints and independent relays are unsupported. The CLI never falls back to public admin APIs.

### External peers

```yaml
apiVersion: chomage.dev/v1
kind: NetworkMember
metadata: {name: laptop}
spec:
  network: backbone
  address: 10.68.0.253
  key: laptop-wireguard
```

The laptop initiates the connection. Omit `machine`, `endpoint` and `relay`. The referenced WireGuard Key must exist. Running `chomage` adds, rotates or removes the hub's peer and matching host route. It preserves node and recovery peers, firewall rules and API permissions. The CLI recognizes external routes by their exact /32, source, interface and metric 2048. Conflicting routes or a disagreement between kernel and stored configuration stop the edit. The laptop itself still needs its client configuration.

### Network status

The [Network controller](../../applications/operator/network.go) watches Networks and NetworkMembers. Changes to a Machine or encrypted Key enqueue each affected network. The CLI and controller [resolve the same inputs](../../configuration/intent/network_plan.go). The controller reads the encrypted declarations without access to Kubernetes Secrets or Talos credentials.

| Ready reason | Meaning |
|---|---|
| `DependencyNotReady` | A referenced resource or reachable endpoint is missing. Its arrival triggers another comparison. |
| `InvalidNetwork` | The current declarations conflict or describe an unsupported topology. |
| `BootstrapRequired` | Run `chomage` to apply and verify the management network. |
| `VerifiedByBootstrap` | These declarations match the last successful CLI verification. |

After checking live peers, routes and Flux delivery, the CLI records a fingerprint of the declared inputs in `Network.status.verifiedPlan`. Reconciliation always checks the live infrastructure again. A matching fingerprint conveys no evidence of a recent handshake or subsequent host drift.

```sh
chomage kubectl -n chomage-apps describe networks.chomage.dev backbone
```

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
