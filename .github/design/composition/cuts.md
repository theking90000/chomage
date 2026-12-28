# Change the boundary before adding an agent

[Design](../README.md) / [Publication example](inside.md)

A catalog must show a manual and a price list for the same edition. A new
price becomes available a minute before the corresponding manual. What
should a reader see during that minute?

Assume the previous complete edition may still be served. Compare
[all four old and new combinations](independence.md). Try several ways
of meeting that promise.

## Put the decision in the publication

```text
  Manual B ---+
              +--> complete edition B --> publish one reference
  Prices B ---+                                   |
                                              reader
```

If both documents have the same publisher, destination, readers and
retention requirements, one immutable edition and one switch may be
enough. The producer withholds the switch until a complete copy is
available. Readers select the edition once for the whole operation.

**Counterexample.** The price list has a more restricted audience. A
single freely accessible bundle would disclose it to manual readers.

## Put the decision in the consumer

```text
  Manual versions ----+
                      +--> consumer selects a common edition --> reader
  Price versions -----+
```

This works when the consumer can observe comparable edition identities
and can still retrieve both parts of the chosen edition. The publications
remain independent. If the manual producer removes old editions
immediately, a successful comparison can expire before the next read.

**Counterexample.** A second consumer must duplicate a complicated
selection rule and now disagrees about which pairs are compatible.

## Put the decision in a shared publication

```text
  Verified manual address --+
                            +--> publish a compatible pair
  Verified price address ---+         |
                                  consumers
```

A separate owner may be justified when several independent consumers
need the same decision. It must protect the meaning of the published pair,
preserve independent access restrictions and maintain its own references.
It cannot keep either document alive by publishing addresses alone.

## Try changing the promise

If prices refer to a permanently stable item identifier and the manual
need not share a version, the edition check may be unnecessary. Establish
that with the reader before building it. Simplifying a boundary must not
silently weaken the promised result.

The same collection of tools admits several designs. Decide which actors
can actually establish the agreed behavior and how many independent
decisions the operator must maintain.
