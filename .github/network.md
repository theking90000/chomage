# Network and NetworkMember

Network maintains both resource definitions and publishes each member’s
WireGuard routes in `NetworkMember.status.topology`. The operator owns the
declarations.

```text
NetworkMember "beacon" --- spec.network ---+
                                           +--> Network "backbone"
NetworkMember "laptop" --- spec.network ---+
```

A [Network](../packages/network/crds/networks.yaml) defines a private IPv4
subnet. Each [NetworkMember](../packages/network/crds/networkmembers.yaml)
names a network and declares its own address. Its required `spec.key` names
the [Credential](credentials.md) holding the base64 private key printed by
`wg genkey`. Network accepts the trailing newline. An optional endpoint
tells peers where to initiate a connection.

To produce `spec.encrypted` for a new key, run

```sh
wg genkey | age -r "$RECIPIENT" | base64 -w0
```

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
```

Each address, derived public key and advertised endpoint must be unique
within the network. Use a canonical subnet with usable host addresses.
Exclude the network and broadcast addresses. Endpoints are IPv4 addresses
outside that subnet with a nonzero UDP port. The two peers also fit in a
/30. No address is reserved for an implicit member.

## What a member sees

Network resolves each member’s Credential with the [age identities](identity.md)
supplied to the reconciler. It derives the public keys, clears the private
key bytes and plans routes once per network. For example, `laptop` might
receive this status.

```yaml
status:
  revision: "sha256:..."
  publicKey: xUcY1EKI+qLoYEw8bfiAYMpNALQjdADWLIhD3nwvHXk=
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

## Ownership and validation

Network writes only changed statuses through the status subresource.
Each write requires the observed member version. The next round verifies
the result. A sole member has an empty peer list. A missing network,
unavailable key or invalid topology blocks that network and clears its
stale views. Other networks continue independently.

[`network.Current(ctx, name)`](../packages/network/reconcile.go) reads
published views without decrypting Credentials. The shared revision covers
the network and member declarations, derived public keys and routes.
Missing, inconsistent or partially published views return `ErrIncomplete`.
When combining views, require the same network and revision.

The revision describes the inventory observed by Network. A Credential
rotation becomes visible after Network reconciles it. A published view
does not establish peer reachability or prove that a source has finished
publishing a commit.

## Userspace connections

The [distribution](../distribution/chomage-k8s/main.go) calls
`network.WithClients(ctx)` once per Resources inventory before starting
the runner. It defers the returned cleanup until the run ends.

```text
TalosEnrollment ----+
                    +--> network.ClientFromContext(ctx, member) --> DialTCP / DialUDP
Kubernetes client --+
```

[ClientFromContext](../packages/network/client.go) checks the current
view and resolves the source Credential with the caller's identities on
every lookup. It shares one [userspace device](../packages/network/wireguard/network.go)
per member across rounds. A new revision replaces the device on lookup.
An advertised endpoint sets the local UDP listen port. Otherwise the OS
assigns a port. Host interfaces and routes stay unchanged.

Each destination is a `netip.AddrPort` with a peer's private address and a
service port. Only derived /32 destinations are dialable, including
those routed through a relay. The library never falls back to a host
route. Opening the network or a UDP connection does not prove reachability.

Callers close their own connections. Run cancellation or cleanup releases
the devices. A temporary GRUB handoff uses its own disposable key pair
and device. For an indirect management route, [RelayMember](../packages/network/route.go)
resolves the next hop from the published /32 and peer key. The workstation borrows the management
member's existing device for the outer route. A separate userspace
WireGuard session carries authenticated maintenance traffic over that
device. Its link-local addresses are private to the session. Closing the
session leaves the member device available to other callers.
