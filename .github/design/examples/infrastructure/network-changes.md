# Change a network without losing the observer

[Design](../../README.md) / [Infrastructure example](README.md) / [Machines](machines.md)

Suppose two outbound-only members rely on an explicit relay. The
[WireGuard planner](../../../network.md#what-a-member-sees) can derive the
complete desired routes. That answers a different question from whether
the intermediate live states preserve a management path.

```text
  Initial

   laptop (.2) -----> beacon (.1) <----- phone (.3)

  Intended

   laptop (.2) -----> atlas  (.4) <----- phone (.3)
```

All addresses here are in `10.68.0.0/24`. The two outside members need to
reach each other. In the initial view of `laptop`, `10.68.0.3/32` belongs
to the peer for `beacon`. In the intended view it belongs to `atlas`.
The reverse path must also work.

Under the [example planner's rule](../../../network.md#what-a-member-sees),
adding `atlas` as another relay leaves `beacon` selected because its
address is lower. The intended view assumes `beacon` no longer offers the
relay role. Ending that offer and actually disabling forwarding for old
users have different consequences.

## Who can prove what?

| Owner | Can verify |
|---|---|
| Network planner | Exactly one next peer per destination for the selected membership and revision |
| Owner of each participating host | Intended configuration, current routes, keys and actual forwarding settings it owns |
| Relay operator | That the service it offers can forward the intended traffic under its policy |
| Management client | A fresh authenticated operation over the intended path |

Publishing a relay offer does not enable forwarding. The declaration
requires a real owner for that effect. Assign one owner if the host and
relay roles share a setting.

## Safe correction is a separate condition

Before moving a route, establish how to recontact both ends if the next
write interrupts the session. A second verified path or an independently
controlled means of restoring the prior configuration can provide this.
A working connection that will be invalidated by the edit cannot prove
that condition.

One possible transition establishes the new relay while the old one is
still available, verifies it independently, transfers the route with
the necessary return path, and verifies a fresh application exchange.
Retire old access only after all dependents have moved. Each owner must
recognize the intermediate states from current evidence. Avoid assigning
the same destination to competing peers as a shortcut.

If the topology contract expresses only the final state and no safe
intermediate configuration is available, withhold the disruptive change.
Report which route would be lost and what independent access is missing.

## Cheap changes should stay cheap

Adding a new peer that leaves every current management route intact can
be evaluated independently. Compare the views that actually changed and
update only the affected hosts. A no-op topology edit should create no
live writes. A peer-key replacement or removal of the last relay deserves
the same loss-of-contact analysis as the example above.

[Draw every possible intermediate state](relay-move.md) to check whether
the proposed move can meet the chosen continuity requirement.
