# Network and NetworkMember

Network maintains two resource definitions and derives WireGuard routes
on demand. The operator owns the declarations.

```text
NetworkMember "beacon" --- spec.network ---+
                                           +--> Network "backbone"
NetworkMember "laptop" --- spec.network ---+
```

A [Network](../packages/network/crds/networks.yaml) defines a private IPv4
subnet. Each [NetworkMember](../packages/network/crds/networkmembers.yaml)
names a network in the same inventory and declares its own address and
WireGuard public key. Each member must also name the [Credential](credentials.md)
holding its private key in `spec.key`. Network derives routes without reading
Credentials. An optional endpoint tells peers where to initiate a connection.

Membership follows `NetworkMember.spec.network` alone. Add or delete one
member declaration to join or leave. Change that field to move a member.
The Network declaration stays unchanged.

## Two declared peers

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
  key: beacon-wireguard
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
  key: laptop-wireguard
  publicKey: xUcY1EKI+qLoYEw8bfiAYMpNALQjdADWLIhD3nwvHXk=
```

The example uses disposable public keys. Each address, public key and
advertised endpoint must be unique within the network. Use a canonical
subnet with usable host addresses. Exclude the network and broadcast
addresses. Endpoints are IPv4 addresses outside that subnet with a
nonzero UDP port. The two peers also fit in a /30. No address is reserved
for an implicit member.

## What a member sees

[`network.Current(ctx, name)`](../packages/network/reconcile.go)
reads the Network and NetworkMember declarations through Resources,
validates the selected network and returns one member's view in memory.
For `laptop`, the view contains this topology.

```yaml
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

## Ownership and validation

```text
Network reconciler ------ maintains -----> two CRDs

Network.spec -----------+
                        +---> network.Current ---> member view
NetworkMember.spec -----+
```

The reconciler converges when Resources serves the two expected CRDs.
It never writes to instances. NetworkMember has no status subresource.
A caller can derive routes with all peers offline.

`Current` lists both kinds in the supplied inventory on each call.
A sole member has an empty peer list. Invalid addresses or keys, duplicate
identities and unreachable pairs fail validation. A missing member or
parent, a terminating input, a truncated list or a failed API read yields
an error and no usable view.

When using two views together, require the same network and revision.
The revision covers the names, identities and specs of the selected
network and its members. Read both views again if their revisions differ.

Each read reflects the declarations visible in Resources. A source
publishing several declarations must account for intermediate states.
The caller applying routes to a machine must preserve management access.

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
service port. Only derived /32 destinations are dialable, including
those routed through a relay. The library never falls back to a host
route. Opening the network or a UDP connection does not prove reachability.

Share one open network across connections from the same member. Avoid
running two devices with the same key because peers can switch between
their endpoints. Close the connections before closing the network. Reopen
it when the source identity or topology changes.
