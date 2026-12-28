# Can a maintainer change one part alone?

[Design](../README.md) / [The catalog](convergence.md)

The manual publisher changes how it stores editions. It can still supply
the same retained address, access restrictions and edition guarantee.
What has to change in Prices? In the catalog? In a reader?

```text
   Old store ----+                     Old store ----+
                 |                                   |
                 v                                   v
             publisher                         publisher
                 |                                   |
     internal storage key                    edition address
         /       |       \                           |
        v        v        v                          v
     search   catalog    reader             [ existing consumers ]
```

Suppose the left-hand consumers derive storage paths themselves. One
apparently local change forces a coordinated edit in every consumer. On
the right, a publisher that already has an edition address can change its
storage without coordinating any consumer edit.

If readers need direct storage access for independent recovery, concealing
the storage key breaks a real requirement. Make export a separate public
promise with the necessary identifiers and permissions. Keep it out of the
ordinary reading path.

## Test independence in the other direction

The price publisher now serves two audiences. The manual stays public.
Can the catalog still publish a single pair? Maybe the pair itself reveals
the existence of a private price. This change alters what a consumer is
allowed to observe. It rightly requires reviewing the interaction.

A useful boundary confines changes to those who rely on the changed
behavior. It cannot make changes to that behavior free.

## Count the decisions a person must maintain

Compare two ways of translating an edition into a destination.

| Where is the choice made? | What a maintainer must keep in agreement |
|---|---|
| Each consumer computes a destination | The rule, its upgrades and its failure behavior in every consumer |
| Publisher supplies a durable address | One rule plus an address lifetime and access contract |
| Another service maps edition to address | Its mapping, access to both systems, availability, stale results and removal |

The second option is attractive when the publisher already knows the
answer. A separate service can be justified if several publishers cannot
supply a mapping that an independent party can actually maintain.
Otherwise the extra service creates more decisions than it removes.

For a proposed split, change one underlying fact on paper and circle every
piece that has to change with it. If all the circles move together, try
[another boundary](cuts.md).
