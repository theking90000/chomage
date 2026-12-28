# Which fact establishes the complete network?

[Design](../../README.md) / [Infrastructure example](README.md) / [Publication](publication.md)

A source editor accepts the members of `backbone` as one decision.
An API publisher has exposed `beacon-backbone` but has not yet exposed
`laptop`. A planner lists one member successfully.

```text
    World A   accepted members     beacon-backbone
              visible members      beacon-backbone

    World B   accepted members     beacon-backbone, laptop
              visible members      beacon-backbone
```

An empty peer list for `beacon-backbone` is correct only in A. Another
successful read of the same visible objects cannot distinguish the two.

## Compare different publication contracts

**One complete declaration.** If the same party owns all membership and
the network fits one atomic declaration, the reader can obtain subnet and
all members together. An empty set can be explicit. The publisher still
has to establish which source selection is current. This design changes
who can edit an individual member and how concurrent edits conflict.

**Separate members with explicit expected membership.** A protected
selection can name the exact members and bind the relevant contents.
The reader compares the complete expected set with the observed set.
Seeing an empty list becomes useful only with positive evidence that
nothing was expected. A membership record that can be changed by one
member without authorization cannot certify the whole.

**An existing authoritative inventory.** If the actual source is an API
whose accepted live members *are* the intended set, a consistent read of
its entire scope may suffice. If the API only reflects a different
authority being copied in, its successful list cannot prove that the
copy has finished.

## What should remain independent?

A consumer of a complete view should not need the repository credential
or knowledge of branch names. Put the proof where the exact publication
can be established and expose the required observation through the
[chosen public contract](resources.md).

Independent member ownership can justify separate resources. One network
with a single editor can justify testing the smaller alternative.
Neither decision implies the need to [publish a computed topology](topology.md).

**Open for the separate-member design.** Specify the authority selecting
the set and how a delayed publisher is prevented from making a superseded
choice current. A missing proof leaves dependent route changes unresolved.
