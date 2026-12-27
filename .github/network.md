# Derive WireGuard peers

**Proposal.** Given a Network and its NetworkMembers, publish the view from
each member. This can converge with every computer switched off. Live
connectivity is an observation made by whoever uses that view.

Network knows the subnet, addresses, public keys, endpoints and willingness
to relay traffic. It never reads a Machine, chooses an administrator, opens
a private key or contacts a node.

## Two declared peers

The following example uses placeholders for the public keys.

```yaml
apiVersion: networking.chomage.dev/v1
kind: Network
metadata:
  name: backbone
spec:
  subnet: 10.68.0.0/24
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: beacon-backbone
spec:
  network: backbone
  address: 10.68.0.1
  endpoint: 192.0.2.10:51820
  publicKey: <beacon WireGuard public key>
  key: beacon-wireguard-1
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: laptop
spec:
  network: backbone
  address: 10.68.0.2
  publicKey: <client WireGuard public key>
  key: laptop-wireguard-1
```

## What a member sees

Network writes the following to `beacon-backbone` through the status
subresource.

```yaml
status:
  revision: <digest of the current network and member inputs>
  topology:
    address: 10.68.0.1/32
    peers:
      - publicKey: <client WireGuard public key>
        allowedIPs: [10.68.0.2/32]
```

The corresponding view on `laptop` has the same revision.

```yaml
status:
  revision: <same digest>
  topology:
    address: 10.68.0.2/32
    peers:
      - publicKey: <beacon WireGuard public key>
        endpoint: 192.0.2.10:51820
        allowedIPs: [10.68.0.1/32]
```

The laptop initiates the connection. Beacon learns the laptop's endpoint
from authenticated traffic. No third peer exists. On this subnet `.254` is
available to any explicitly declared member. A /30 can hold this entire pair.

The public key in the declaration lets Network calculate routes without
decrypting [Keys](credentials.md#keep-one-key-per-version). The optional
`key` names a private credential version for an authorized consumer. A peer
managed elsewhere can publish only its public key. Before using a private
key, a consumer verifies that its public half matches the declaration.

## One comparison per network

The [planner](../packages/network/topology.go) assigns destinations. The
[reconciler](../packages/network/reconcile.go) maintains the [Network](../packages/network/crds/networks.yaml)
and [NetworkMember](../packages/network/crds/networkmembers.yaml) definitions
and publishes at most one changed member per network per pass.

| What Network observes | Smallest action |
| --- | --- |
| Missing network, incomplete inventory or uncertain ownership | Report the missing evidence. Preserve existing status. |
| Duplicate address, public key or endpoint, or an unusable host address | Block publication for this network and identify the conflict. |
| One or both peers advertise an endpoint | Assign the destination /32 directly to its own public key. |
| Neither advertises an endpoint | Use the lowest numeric address among members with an endpoint and explicit `relay: true`. Without one, report the unreachable pair. |
| The calculated view differs | Recheck the inputs and writer, conditionally update that member's status and read it back. |
| All current views match | Return `Converged` without a write. |

Use canonical private IPv4 subnets with usable host addresses. Exclude the
network and broadcast addresses. Keep endpoints outside the tunnel subnet.
Sort peers and destinations numerically. A relay receives direct routes to
both clients. Each client assigns the other client's /32 to the relay along
with the relay's own /32. Each destination has exactly one next hop. The
relay must actually forward traffic for such a path to work.

## Can I use this status?

Network owns the public read operation `network.Current`. It reads
Resources again, checks the authenticated status writer and compares the
revision against the complete inputs. Hash the namespace, names, UIDs and
specs of the network and its members in name order. Exclude status and
resource versions to avoid a write triggering its own invalidation.
Use resource versions separately for conditional writes.

If publication stops halfway, the two views may disagree. Withhold use of
stale views even if the old pair still agrees with itself. Consumers never
recompute peer selection. A fresh API may need to republish every view.

An API list can succeed while declarations are still loading. Without
evidence that the source inventory is complete, a missing member cannot
authorize withdrawing a live peer. A consumer also needs evidence of
ownership and withdrawal of the exact old assignment. Preserving an
existing tunnel while evidence is missing grants no new access.

The direct and relay rules come from `Topology.LinksVia` on
[`main`](https://github.com/theking90000/chomage/blob/50dda719f013a6e45713c3150af62e6f42613e29/applications/networking/plan/plan.go).
Leave out the machine lookup, cluster roles and synthetic recovery peer.
