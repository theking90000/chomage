# Two uses of one network

[Design](../../README.md) / [Infrastructure example](README.md) / [Machines](machines.md)

The network planner owns the desired topology. Other agents configure
interfaces or use a private path. Planning can converge with all peers
offline. The ability to reach a service requires its own observation.

This example uses published peer views. Try [removing that choice](topology.md)
or [changing how the complete set is expressed](membership.md).

## One concrete binding

The following fragment names two explicitly declared members. It shows
relationships only. It cannot authorize installation. Here the host
`beacon` uses member `beacon-backbone`. The [standalone network example](../../../network.md#two-declared-peers)
uses the shorter member name `beacon`. These are separate examples.
Use one consistent member name for the selected address and key.

```yaml
kind: TalosEnrollment
metadata:
  name: beacon
spec:
  machine: beacon
  network:
    member: beacon-backbone
    accessFrom: laptop
```

```text
  Network backbone
       |
       +-- beacon-backbone   10.68.0.1    endpoint 192.0.2.10:51820
       +-- laptop            10.68.0.2    initiates contact

  Target view  +  matching key    Source view + matching key
               |                              |
               v                              v
     Managed host configuration     Caller-owned WireGuard device
               |                              |
          Talos API <----- TLS over one TCP connection
```

- **Target.** Apply the current view of `beacon-backbone` to the intended
  machine. Verify persistent configuration, active address, peer keys
  and route ownership.
- **Source.** Use the current view of `laptop` and its matching private
  capability to open a userspace device. Dial an explicitly routed address.
  Give the open connection and intended TLS identity to the API client.

The source is an ordinary member. Its name confers no administrative
privileges. A change to `accessFrom` alone selects another member to
open the connection. Check whether the target already permits it.
The selection cannot authorize a broader firewall rule. Any required
change belongs to the owner of the target's management policy.

## What crosses the boundary?

Both views must refer to the same network and revision. Establish the
publisher and compare with the current complete declarations. A previous
view may remain stored while the network is invalid. The public topology
contains no private key. The consumer must independently obtain authority
to use the matching identity.

Several connections can share a device. Avoid competing devices for the
same source identity. The [Talos client](../../../talos.md) owns each connection
it accepts. The caller closes the client and the [userspace network](../../../network.md#userspace-connections)
and decides when to observe again over a new path. A lost session says
nothing about disk contents.

The example assumes initial private connectivity is possible. Before
the target can participate, [first contact](first-contact.md) requires
an independently available path. Falling back silently to a public
management endpoint would change the approved exposure.
