# Network and NetworkMember

> **Scope.** This page describes one WireGuard arrangement. Compare
> [the conditions needed by a consumer](design/examples/infrastructure/private-network.md)
> and [the effect of changing a live route](design/examples/infrastructure/network-changes.md).

Network derives the desired WireGuard topology for each member. It can
converge with every peer offline.

```text
Operator writes                    Network reconciles
+--------------------+             +----------------------------+
| Network.spec       |----+        | One network at a time      |
+--------------------+    |        |                            |
                          +------->| Validate all declarations  |
+--------------------+    |        | Select peers and routes    |
| NetworkMember.spec |----+        | Compare each member's view |
+--------------------+             +-------------+--------------+
         | network                               | writes
         v                                       v
    Network name                     NetworkMember.status.topology
```

All declarations and published views pass through Resources. Network
maintains the [Network](../packages/network/crds/networks.yaml) and
[NetworkMember](../packages/network/crds/networkmembers.yaml) CRDs. Its
only writes to instances are to the NetworkMember status subresource.

## Two declared peers

A Network defines a private IPv4 subnet. Each NetworkMember names a Network
in the same namespace and declares its own address and WireGuard public key.
An optional endpoint tells peers where to initiate a connection.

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
  name: beacon
spec:
  network: backbone
  address: 10.68.0.1
  publicKey: Ddd7cN+c15PzssB2EbipOsbyJquv2vORfrYVX+0sgF8=
  endpoint: 192.0.2.10:51820
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: laptop
spec:
  network: backbone
  address: 10.68.0.2
  publicKey: xUcY1EKI+qLoYEw8bfiAYMpNALQjdADWLIhD3nwvHXk=
```

The example uses disposable public keys. Each address, public key and
advertised endpoint must be unique within the network. Use a canonical
subnet with usable host addresses. Exclude the network and broadcast
addresses. Endpoints are IPv4 addresses outside that subnet with a
nonzero UDP port. The two peers also fit in a /30. No address is reserved
for an implicit member.

## What a member sees

Network publishes this view on `laptop`.

```yaml
status:
  topology:
    address: 10.68.0.2/32
    peers:
      - publicKey: Ddd7cN+c15PzssB2EbipOsbyJquv2vORfrYVX+0sgF8=
        endpoint: 192.0.2.10:51820
        allowedIPs: [10.68.0.1/32]
```

The reverse view on `beacon` assigns `10.68.0.2/32` to the laptop's public
key. It omits the endpoint because the laptop initiates the connection.

Each other member's /32 belongs to exactly one peer. A pair connects
directly if either member advertises an endpoint. Two outbound-only
members need an explicit relay. Set `relay: true` on a member with an
endpoint to offer forwarding. The lowest numeric address among eligible
relays wins. Peers and their allowed destinations follow numeric address
order.

For example, enable relaying on `beacon` and add an outbound-only `phone`
at `10.68.0.3`.

```text
    laptop (.2) -----> beacon (.1) <----- phone (.3)

    View from        Peer          Allowed destinations
    beacon           laptop        .2/32
                     phone         .3/32
    laptop           beacon        .1/32, .3/32
    phone            beacon        .1/32, .2/32
```

The Network reconciler never opens a private key, configures an interface,
enables forwarding or tests reachability.

## Reconciliation

Validate the complete network before publishing any view. Recheck the
declarations and writer before each conditional status update. Read the
result back. A change requests another round. Matching views require no
writes.

| Observation | Result |
| --- | --- |
| Complete network with zero or one member | An empty network converges. A sole member gets its own /32 and `peers: []`. |
| Member added, edited or withdrawn | Recompute the network and update only changed views. |
| Relay withdrawn | Select the next eligible relay or block the network if one is still needed. |
| Invalid subnet, conflicting identities or unreachable pair | Report `Blocked` for this network and preserve its previous views. |
| Missing parent, incomplete membership or uncertain publication | Report `Unknown`. Preserve existing views and continue independent work. |
| Published topology differs from the derived view | Repair the affected status under current authority. |

## Can I use this status?

A stored view can outlive its inputs or belong to an interrupted round.
Use [`network.Current`](../packages/network/reconcile.go) to check its
publisher and compare it with the view derived from the complete current
declarations. When combining views, require the same network and revision.
The revision is computed on read from names, identities and specs. It stays
out of status so an edit that leaves a view unchanged causes no write there.

**Unresolved contracts.** A successful list can still contain only part of
the source declarations. Network needs evidence of complete publication,
including for an empty inventory, and of who may write and who wrote each
status. These checks remain explicitly unresolved in the reconciler.

## Userspace connections

The [WireGuard library](../packages/network/wireguard/network.go) runs
inside the caller. It opens a private network in memory without changing
host interfaces or routes. It reads no resources or credentials on its own.

```text
Current source member view ----+
                               +--> wireguard.Open --> Network
Matching private key ----------+                        |
                                                        +-- DialTCP(ctx, dst) --> net.Conn
                                                        +-- DialUDP(ctx, dst) --> net.Conn
                                                        +-- Close()
```

Pass the [source view](../packages/network/topology/view.go) from
`network.Current` and the member's raw 32-byte private key. `Open` checks
the key against the declared public key and installs the view's peer
routes. An advertised endpoint sets the local UDP listen port. Otherwise
the OS assigns a port.

Each destination is a `netip.AddrPort` with a peer's private address and a
service port. Only published /32 destinations are dialable, including
those routed through a relay. The library never falls back to a host
route. Opening the network or a UDP connection does not prove reachability.

Share one open network across connections from the same member. Avoid
running two devices with the same key because peers can switch between
their endpoints. Close the connections before closing the network. Reopen
it when the source identity or topology changes.
