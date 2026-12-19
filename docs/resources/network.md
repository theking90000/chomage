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

### Export a client configuration

From the instance checkout, run `chomage export wireguard <member>` with the external NetworkMember's `metadata.name`. The command writes only a wg-quick configuration to stdout. **It contains the member's private key.** Pipe it to a trusted consumer or redirect it to a new private file outside the repository.

```sh
(umask 077; set -C; chomage export wireguard laptop > "$HOME/laptop.conf")
```

Export works offline with the checkout and master passphrase. It decrypts the member and hub keys, derives the hub public key, and uses the declared endpoint. Only the hub's private /32 goes through the tunnel. Export grants no Talos or Kubernetes privileges and makes no changes to the hub. Run `chomage` to apply new or rotated peers.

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

### Why WireGuard changes stay outside Kubernetes

**Pushing a NetworkMember updates the declaration. Run `chomage` from the updated checkout to change the hub.** This applies to removals too. If you delete the laptop from Git, its existing key may still work until the CLI removes the peer and verifies the result.

Talos owns `wg0`. Editing the kernel interface directly would compete with Talos reconciliation. On an installed machine, Talos 1.14.8 [requires `os:admin` for `ApplyConfiguration`](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/system/services/machined.go#L50-L60). Kubernetes RBAC cannot limit that certificate to WireGuard edits. A compromised controller could change the entire machine configuration. We keep this authority on the trusted workstation.

### Options for automatic peer updates

Neither option is implemented. An always-on trusted host outside Kubernetes could follow the approved Git branch and run just the [external peer reconciliation](../../infrastructure/bootstrap/network.go) when the revision changes. This keeps Talos administration outside the cluster.

To move that responsibility into Kubernetes later, prefer a peer-only Talos permission if one becomes available. With Talos 1.14.8, the following design would still give the controller full Talos administration rights.

1. Isolate the Network controller in a bootstrap-owned namespace. Pin its executable independently of the self-updating Application controller. Only bootstrap should be able to replace its code, change its permissions or mount its credentials.
2. Use [`KubeTalosAPIAccessConfig`](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/machinery/config/types/k8s/talos_api_access.go) and a dedicated [`TalosServiceAccount`](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/kubeaccess/serviceaccount/crd_controller.go) for a renewable client certificate. Provide private connectivity to Talos. Derive peer public keys from the encrypted Keys using the operator age identity, or supply only the public keys through a trusted component. Keep the master identity and signing keys out of the Pod.
3. Wait for Flux to apply a complete revision before interpreting a missing member as removal. Reuse the CLI's [peer and route checks](../../infrastructure/bootstrap/talosconfig/external.go), preserve node and recovery access, and verify live state before reporting success. Periodically check for drift even when Git is unchanged.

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
