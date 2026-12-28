# Do we need to publish the computed topology?

[Design](../../README.md) / [Infrastructure example](README.md) / [Private network](private-network.md)

A management client needs a route to `beacon`. Suppose the peer views
are entirely determined by the selected network, complete member set
and agreed routing rules. A fresh reader with all three can calculate
the same answer as the planner.

## Remove the published result

```text
     Complete membership ------> consumer uses topology rules
                                            |
                                    selected peer view
                                            |
                                       uses route
```

For one consumer with access to every public input, the calculation may
be enough. It can use the domain owner's rules without running a separate
status publisher. There is no stored result to go stale and no separate
publisher to authenticate. The consumer still needs current membership,
a known rule version and independent permission to use the intended key.

If different consumers calculate different answers during an upgrade,
the proposal needs a [compatibility contract](../../composition/upgrade.md).
Keeping one calculation in a shared library can reduce maintenance. It
does not ensure all running clients use compatible rules.

## Put publication back for a reason

```text
     Complete membership ---> authorized planner
                                      |
                            protected member views
                                /           \
                       host owner          inspection client
```

A consumer may lack permission to read the entire network. Its native
interface might accept only an already computed peer view. A team may
also want the planned configuration visible while every host is offline.
Those are real reasons to consider publication.

Check what the view itself reveals. A consumer restricted to one member's
view can still learn the peers and addresses needed for that member.
It may also need evidence of the selection's freshness without receiving
every input. The publisher must be trusted for exactly that claim.

## A third possibility

An existing owner already supplies a verified management path. If the
team does not also require control over that topology, try removing both
the planner and the peer declarations.

The [existing Network contract](../../../network.md#can-i-use-this-status)
publishes and checks the computed view. Testing a design without that
publication is a different proposal. It cannot justify skipping an
existing check inside a consumer of the published contract.

All three arrangements need to demonstrate actual reachability before
claiming an operational service.
