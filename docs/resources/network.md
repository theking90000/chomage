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

### How members reach each other

Chomage derives the same routes for Talos and exported clients. Each remote member has exactly one private `/32` in `AllowedIPs`. The network subnet defines the address pool. It never gives one peer the entire subnet.

| Pair | Path |
|---|---|
| Both advertise an endpoint | Direct in both directions. Each knows where to send the first packet. |
| One advertises an endpoint | Direct. The outbound member initiates and the listener learns its return endpoint. |
| Neither advertises an endpoint | Both use the reachable member with `relay: true` and the lowest private IPv4 address. Without one, the plan is rejected. |

For example, suppose `beacon` at `.1` and `west` at `.2` both advertise endpoints, and only `west` relays. A laptop at `.253` and an outbound worker at `.3` each connect directly to **both** endpoints. The laptop assigns `.1/32` to beacon and `.2/32, .3/32` to west. The worker assigns `.253/32` to west for the return path.

A relay can read and forward inner packets. Enable it only on a trusted host that forwards IPv4 traffic between WireGuard peers. Additional endpoints give independent direct paths to their own addresses. Single-relay networks retain the same static configuration.

### Automatic relay failover

Enable `relay: true` on at least two reachable members and apply the network before starting the watchers. The lowest private IP is the initial relay. Each watcher checks traffic between outbound peers through the actual tunnel. A relay answering its own API or ping can still drop forwarded packets.

- For managed outbound peers, use the [trusted workstation watcher and probe DaemonSet](../../infrastructure/networking/README.md#watching-managed-peers). The watcher requires managed relays, a surviving private management path, Kubernetes API access and Git verification before edits. If the failed relay cuts off one of these dependencies, affected checks report unknown and writes stop. Restore the dependency independently. If an interrupted switch leaves groups on different relays, the watcher reunites them on a relay that forwarded traffic, even when each group can still communicate internally. It checks every direction again before reporting recovery.
- For outbound external Linux peers, re-export their configurations and run the [WireGuard watcher](../../infrastructure/networking/README.md#watching-an-external-linux-peer) beside each interface.

Keep clocks synchronized and allow ICMP echo between outbound members. If a laptop sleeps while two workers can still reach each other, the watchers keep the working relay and report partial connectivity with the unanswered addresses. When no indirect peer replies, the watchers try authorized candidates in common one-minute windows. During a trial they move only indirect addresses and LAN routes between authorized keys. They report unavailable until end-to-end traffic resumes. A working alternate stays selected even when the primary returns. Ordinary reconciliation accepts any complete authorized layout. It still checks direct routes, keys and exact grants.

Keep the relevant watchers running. The normal `chomage` command still reconciles once. Restart the watchers after changing declarations or rotating credentials. Connectivity requires a common reachable relay. Probes check member addresses, so LAN reachability beyond a member still needs independent verification.

### Multiple networks and LAN routes

`Cluster.spec.network: backbone` selects the network used for node addresses, etcd, the Kubernetes API, Flannel VXLAN and workstation recovery on `wg0`. Every cluster machine needs a membership there. Give each recovery control plane its own reachable WireGuard endpoint. The workstation connects directly to those control planes using the reserved recovery address. With several control planes, Chomage requires an authenticated Talos version read before selecting a Talos gateway. An open socket alone cannot qualify a stalled host. Verify any reported certificate or identity mismatch before continuing. If one fails, run `chomage talosctl` or `chomage kubectl` again to select a surviving path. Without one, machine state is unknown. Check the endpoint, UDP forwarding and recovery peer configuration before retrying. Changing the selection on an installed cluster does not migrate its management addresses.

With one Network the choice is implicit. When you run `chomage create network` to add a second, the same diff pins the existing network on the Cluster. For handwritten YAML, set `spec.network` yourself. Run `chomage create networkmember` for each additional membership. Each has a separate address and Key. Use distinct UDP ports on the same machine.

For example, a Pi already on `backbone` can offer its LAN to a laptop on a second VPN. The laptop needs only a home membership.

```yaml
apiVersion: chomage.dev/v1
kind: Network
metadata: {name: home}
spec: {subnet: 10.69.0.0/24}
---
apiVersion: chomage.dev/v1
kind: NetworkMember
metadata: {name: pi-home}
spec:
  network: home
  machine: pi
  address: 10.69.0.1
  endpoint: 192.0.2.10:51821
  key: pi-home-wireguard
  routes: [192.168.1.0/24]
---
apiVersion: chomage.dev/v1
kind: NetworkMember
metadata: {name: laptop-home}
spec:
  network: home
  address: 10.69.0.2
  key: laptop-home-wireguard
```

`routes` lists private IPv4 prefixes reachable through this member. Only members of that Network learn them. The same next hop carries the member's address and its routes, including through a relay. Advertising a LAN requires no `relay` permission. Pools and routes must be disjoint across the instance and avoid the pod and service ranges.

Run `chomage` to apply the interfaces and forwarding rules. The Pi forwards home traffic to its advertised LAN and blocks forwarding between VPNs. These rules govern transit. Services running on the Pi still use the host firewall. Chomage manages Talos cluster machines only.

Forward UDP 51821 to the Pi if needed. The LAN router needs a return route for `10.69.0.0/24` via the Pi's **LAN address** unless the Pi is already the gateway. Chomage does not configure NAT or the router. Export `laptop-home` as described below. Its peer gets `AllowedIPs = 10.69.0.1/32, 192.168.1.0/24`.

A future option could enable source NAT (masquerading) on the Pi for traffic from the VPN to the advertised LAN. This would remove the need for a return route, but LAN devices would see the Pi's address as the source of every VPN connection.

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

This laptop initiates connections to every declared endpoint. A reachable external member can also declare its own `endpoint`. Arrange UDP forwarding to the declared port if necessary.

Running `chomage` reconciles peer keys, host routes and WireGuard UDP rules on the managed nodes. An external peer needs an explicit [ClusterAccess](#clusteraccess) grant to reach the control plane APIs. The CLI recognizes external routes by their exact /32, source, interface and metric 2048. Conflicting routes or a disagreement between kernel and stored configuration stop the edit.

### Export a client configuration

From the instance checkout, run `chomage export wireguard <member>` with the external NetworkMember's `metadata.name`. The command writes only a wg-quick configuration to stdout. **It contains the member's private key.** Pipe it to a trusted consumer or redirect it to a new private file outside the repository.

```sh
(umask 077; set -C; chomage export wireguard laptop > "$HOME/laptop.conf")
```

Export works offline with the checkout and master passphrase. It derives the public keys of direct peers and outputs only the selected member's private key. A member with an endpoint gets a matching `ListenPort`. The export grants no Talos or Kubernetes privileges. After topology or key changes, run `chomage` and re-export the configurations of affected external devices.

### Network status

The [Network controller](../../applications/chomage/operator/network.go) watches Networks and NetworkMembers. Changes to a Machine, ClusterMember or encrypted Key enqueue each affected network. A Cluster change rechecks membership across the namespace. The CLI and controller [resolve the same inputs](../../configuration/intent/network_plan.go). The controller reads the encrypted declarations without access to Kubernetes Secrets or Talos credentials.

| Ready reason | Meaning |
|---|---|
| `DependencyNotReady` | A referenced resource or reachable endpoint is missing. Its arrival triggers another comparison. |
| `InvalidNetwork` | The current declarations conflict or describe an unsupported topology. |
| `InvalidMembership` | A participating Machine has conflicting roles, an invalid role or a reference to another Cluster. |
| `NoManagedMembers` | The topology is valid and no peer has a ClusterMember role. This includes standalone Machines. External owners verify connectivity, so readiness remains unknown. |
| `BootstrapRequired` | Run `chomage` to apply and verify the network on its managed machines. |
| `VerifiedByBootstrap` | These declarations match the last successful CLI verification. |

After checking live peers, routes and Flux delivery, the CLI records a fingerprint of the subnet, members, addresses, endpoints, relay settings, routes, referenced Machine addresses and roles, and encrypted WireGuard keys in `Network.status.verifiedPlan`.

`status.verifiedPlanRecordedAt` is the UTC time when bootstrap recorded that fingerprint. A new fingerprint and its time are written together. An unchanged run leaves the time alone. Older records without a timestamp have unknown age until the fingerprint changes.

A match describes the last topology verification. It says nothing about current handshakes, subsequent host drift or [ClusterAccess](#clusteraccess) firewall grants. Run `chomage --plan` to check live host differences. The CLI verifies the firewall separately, even when the topology fingerprint matches.

```sh
chomage kubectl -n chomage-apps describe networks.chomage.dev backbone
```

### Why WireGuard changes stay outside Kubernetes

**Pushing a NetworkMember updates the declaration. Run `chomage` from the updated checkout to update the Talos nodes.** This applies to removals too. If you delete the laptop from Git, its existing key may still work until the CLI removes the peer from every affected node and verifies the result.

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

Declare each additional control plane with another ClusterMember referencing the same Cluster and a distinct Machine. For example, to grow the workshop to three, add the following declarations alongside the two Machines and their NetworkMembers.

```yaml
apiVersion: chomage.dev/v1
kind: ClusterMember
metadata: {name: east-workshop}
spec: {cluster: workshop, machine: east, role: controlplane}
---
apiVersion: chomage.dev/v1
kind: ClusterMember
metadata: {name: west-workshop}
spec: {cluster: workshop, machine: west, role: controlplane}
```

All members share the Cluster's signers. Document order has no effect on trust or role. The lowest private control plane IP with an endpoint supplies the default client address. You can validate the complete collection offline with `chomage --validate`. For a new cluster, install one control plane first. Then declare the other two and [run Chomage again](../../infrastructure/bootstrap/installation/README.md#adding-control-planes).

Use `worker` for a worker. A standalone Machine can be declared before deciding whether it will join the cluster. Each machine can have one cluster role. Bootstrap infers the necessary firewall rules directly from membership. Workers can reach the Kubernetes API. Control planes can also reach the Talos API on other nodes. These rules and recovery access are independent of explicit grants.

### Kubernetes API availability

A control plane behind NAT can omit its WireGuard endpoint. It initiates connections to the listening peers and participates in etcd and the private Kubernetes API. The workstation reaches its Talos API through a listening control plane. Give at least two control planes reachable endpoints for workstation failover.

With multiple control planes, bootstrap configures each node's Kubernetes endpoint as `https://api.chomage.invalid:6443`. Each [Talos static host entry](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/network/static_host.go) binds that local name to one control plane's private WireGuard address. [KubePrism](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/k8s/kubeprism_endpoints.go) uses the configured endpoint on workers and also has a local API server on control planes. A new connection can try the other addresses when a server goes offline. The host list stays in place for returning servers. This works independently of public discovery, CoreDNS and the administrator's workstation.

Run `chomage` with all nodes healthy to install the private endpoint on an existing cluster. The CLI verifies the service account issuer against Kubernetes and preserves it when updating the endpoint, even if its URL contains an older member's address. The issuer identifies tokens and does not determine where a node sends API requests. A custom cluster URL or conflicting host alias stops the edit.

## ClusterAccess

```yaml
apiVersion: chomage.dev/v1
kind: ClusterAccess
metadata: {name: laptop}
spec:
  cluster: workshop
  networkMember: laptop
  apis: [kubernetes]
```

This allows the laptop's WireGuard address on the cluster management network to connect to the Kubernetes API on the control plane. It grants no credentials or API privileges. Each source is a single `/32`. Routed LANs and other members receive no access through the grant.

`apis` selects one or both built-in control plane endpoints. Chomage uses the same ports as the inferred node rules. These names are independent of Kubernetes Service objects.

| API | TCP port |
| --- | --- |
| `kubernetes` | 6443 |
| `talos` | 50000 |

Use `chomage create clusteraccess` or commit the YAML yourself. Run `chomage --plan` to preview and `chomage` to apply. Flux syncs the resource. Only bootstrap can change the Talos firewall.

Grants combine by union. To revoke access, remove the API from every matching grant or delete the grants, then run `chomage` from the updated checkout. Bootstrap never generates ClusterAccess resources from ClusterMember.
