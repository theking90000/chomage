# Can two systems rely on the same spare?

[Design](../README.md) / [Composition](README.md)

A document service and an image service each need three units of
capacity. Each can move to a spare machine with four free units if its
own machine fails. Neither service sends the other any information.

```text
     Building one                         Building two
     +-------------------------+           +--------------------+
     | Documents   need 3 -----+---------->|                    |
     |                         |           | Spare   capacity 4 |
     | Images      need 3 -----+---------->|                    |
     +-------------------------+           +--------------------+
```

Both services can pass a replacement exercise in isolation. Can the
team promise that its illustrated manual will still be available after
either building fails?

| Loss | Capacity needed on spare | Can both parts run? |
|---|---:|---|
| Documents machine | 3 | Yes |
| Images machine | 3 | Yes |
| Building one | 6 | No |
| Building two alone | 0 | Yes, with no remaining spare |

Assume access and data survive in all cases. These figures concern
capacity alone. If the promise is limited to one machine failure before
repair, the existing spare can be sufficient. A building failure changes
the answer.

## Which connection was missing?

Both services depend on the same finite supply. A read of “four units
free” does not reserve four units for either one. No direct conversation
between the services can create the missing two units.

Independent reservations would expose the shortfall before the failure.
To cover the building loss, put more capacity outside that building.
For example, move one primary machine to a third independent location.
Moving a workload among the same surviving four units cannot help.

A shared capacity owner might instead allocate the available capacity
to Documents first. Serving a text-only manual is a different promise
that requires agreement from the reader.

## Draw the dependence without inventing a coordinator

```text
     Documents ---- needs 3 ----+
                                +---- capacity owner can promise 4 total
     Images ------- needs 3 ----+
```

The owner can be an existing service or a prior allocation the operator
can enforce. The participants do not need to discover each other.
They do need an honest statement of what is available to each during a
shared failure.

Contrast this with [one retained copy serving many readers](shared.md).
Some promises can be reused. A finite allocation cannot be counted twice
when both consumers might need it at once.
