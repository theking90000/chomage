# Tunnel

A `Tunnel` defines a private network for the cluster. Add the following resource alongside the [first Machine](machine.md#new-machine) **before enrollment** to choose WireGuard. It can live anywhere in the same repository. The name `backbone` is arbitrary. The hub must refer to the Machine's `metadata.name`.

```yaml
apiVersion: chomage.dev/v1
kind: Tunnel
metadata:
  name: backbone
spec:
  hub: beacon
  endpoint: 192.0.2.10:51820
  subnet: 10.68.0.0/24
```

## Which address goes where?

| Address | Example | Who uses it |
|---|---|---|
| `Machine.spec.address` on the VPS | `192.0.2.10` | Bootstrap reaches Debian over SSH for the handoff. |
| `Machine.spec.address` on a LAN guest | `192.168.10.11` | The workstation must be able to reach the guest during enrollment. A private address is sufficient on that LAN. |
| `Tunnel.spec.endpoint` | `192.0.2.10:51820` | Remote peers use this public UDP destination to reach the hub. It can differ from the hub's management address. |
| `Tunnel.spec.peers.beacon.address` | `10.68.0.1` | Kubernetes and etcd use the private node address on `wg0`. Bootstrap records it in Git. |

For a home guest behind NAT, the two packet paths look like this.

```text
During installation
  CLI ── SSH with boot configuration ──► 192.168.10.11 (LAN guest)

After installation
  CLI ─────────── WireGuard operator ───────────► 10.68.0.1
  LAN guest ── outbound UDP via the home router ──► 192.0.2.10:51820 (hub)
  10.68.0.2 ◄──────────── WireGuard ─────────────► 10.68.0.1
```

Talos configures the link before Kubernetes starts. Kubernetes uses the private node IPs and Flannel carries cross-node pod traffic over the link. The workstation can go offline. A second worker also connects to the hub. Traffic between workers is decrypted and forwarded there, then encrypted again for its destination. The hub must support forwarding and is a single point of failure.

The UDP endpoint needs to reach the hub's listener on the declared port. The installer uses a 1420-byte tunnel MTU and checks that the IPv4 uplink can carry at least 1480 bytes. A smaller limit elsewhere along the path still needs checking. A spoke such as `localvm` initiates its own connection to the hub. The [network renderer](../../infrastructure/networking/) uses a [keepalive](https://www.wireguard.com/quickstart/#nat-and-firewall-traversal-persistence) for NAT. An operator still needs a route to the guest for initial setup. Web and DNS destinations are independent of this tunnel.

## Fields

| Field in `spec` | Meaning |
|---|---|
| `hub` | The single control plane in this topology. Reference the resource name, even if the hostname differs. |
| `endpoint` | Public IPv4 address and UDP port. Keep 53, 68 and 4789 free for host DNS, DHCPv4 and the cluster overlay. A worker cannot use its own management IP as the hub endpoint. The initial renderer supports the same port on both sides of any forwarding rule. |
| `subnet` | Canonical private IPv4 range for node addresses. Choose a range distinct from provider and home networks, management sources, pod addresses (`10.244.0.0/16`) and services (`10.96.0.0/12`). |
| `peers` | Bootstrap records a stable private address and WireGuard public key per enrolled machine. |
| `operator` | Bootstrap reserves the highest usable address and a dedicated public key for the CLI. |

Omit both generated fields when declaring a network. In the example the hub gets `10.68.0.1`, the first worker gets `10.68.0.2`, and the operator uses `10.68.0.254`. The operator is a management peer only. Its address can never be assigned to a guest.

## Enrollment and recovery

1. Run `bootstrap --validate` and `bootstrap --plan`. Verify the displayed management, UDP and internal addresses.
2. Commit the declarations on `main`. Run `bootstrap`. Enrollment checks the physical network and stores the public assignment, encrypted private key and platform identity in one Git checkpoint. You can stop before approving a reboot.
3. On a replacement workstation, clone that revision and use the same master password. Bootstrap verifies the public network, hardware UUID and matching private key. The WireGuard key stays out of the restored operator profile.

The installed hub accepts public IPv4 administration traffic only on the chosen WireGuard UDP port. Talos TCP 50000 and Kubernetes TCP 6443 are reached through the private hub address. The generated firewall also allows required internal cluster traffic. An upstream provider firewall must allow the selected UDP port. Choose a stable public endpoint and ensure source filtering on the physical network.

Bootstrap starts an in-process WireGuard peer and gives the two native clients a loopback connection limited to the hub APIs. It does not change host routes or require root. The [operator key](key.md) is in the instance and is never sent to any guest. On another computer with a trusted clone and the password, use the same commands.

```sh
chomage kubectl get nodes
chomage talosctl --nodes 10.68.0.1 version
```

Talos configures [WireGuard](https://docs.siderolabs.com/talos/v1.14/reference/configuration/network/wireguardconfig) before Kubernetes starts. [Node and etcd address selection](https://docs.siderolabs.com/talos/v1.14/networking/multihoming) use the assigned private address. See [networking](../../infrastructure/networking/) for constraints.

## Adding workers

Add a [worker Machine](machine.md#new-worker) anywhere on `main` and run `bootstrap`. You may also declare it alongside the hub. The following example uses `beacon` and `arm` as the machine names.

1. Ensure the worker can reach the hub over UDP. The hub learns the source endpoint from authenticated packets. Multiple workers can share a changing public NAT address.
2. Approve `enroll arm` to publish the identity and encrypted peer key. The cluster keeps its existing authority.
3. With exclusive administration and a provider recovery route, `review peers arm` permits a sensitive configuration read and dry run on the existing machines. Each host has a separate approval, such as `peer beacon arm`. Bootstrap tries the update for up to five minutes and persists it without reboot once the network and cluster checks pass. An approved update can remain active even if you stop before rebooting the guest.
4. **Approving `erase arm <disk>` replaces Debian on the displayed disk.** The configuration travels through pinned SSH. Once Talos and Kubernetes agree on the new worker, `bind arm` completes enrollment. Workers never initialize etcd.

After interruption, run the same command from a current clone. Bootstrap verifies completed changes and stops on conflicting state. Allow a pending [Talos trial](https://docs.siderolabs.com/talos/v1.14/configure-your-talos-cluster/system-configuration/editing-machine-configuration) to roll back before retrying. See the [installation checkpoints](../../infrastructure/bootstrap/installation/README.md#durable-recovery-points).

## Limits

The hub endpoint must stay reachable. Moving a bound cluster to a new network or removing a live peer needs a separate migration. A hand edit of a recorded assignment fails the credential checks. One operator identity can roam between workstations. Use it from one workstation at a time. See the [verification record](../progress.md) for what still needs a lab trial.
