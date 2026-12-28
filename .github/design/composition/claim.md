# Can two replacements spend one decision?

[Design](../README.md) / [Lost reply](repetition.md)

A buyer authorizes one dispatch of a printed manual. During replacement
two workers can briefly run. Both know the same decision. They share an
initially unused record. Can an extra write to that record prevent a
second dispatch?

```text
     r    read whether the decision is unused
     c    mark it used
     d    dispatch if permitted
```

Assume one attempt per worker, no crash yet and an immediately visible
record. A worker that reads “used” skips its remaining work. Each
successful dispatch sends one request to the carrier.

## Preserve each worker's order

Use lowercase letters for the first worker and uppercase for the second.
Interleave the two triples. Choosing three of six slots for the first
worker gives twenty orders.

| Rule | Illustrative order | Duplicate dispatches possible in |
|---|---|---|
| Check, dispatch, then record use | `r R d D c C` | 18 of 20 orders |
| Check, record use unconditionally, then dispatch | `r R c C d D` | 12 of 20 orders |
| Check, claim only if still unused, then dispatch only for the winner | `r R c C d D` | 0 of 20 orders |

In the first row only two completely sequential orders prevent both
workers seeing “unused”. In the second, a duplicate occurs when both
reads precede either mark. There are two ways to place the reads and
six ways to interleave the remaining pairs. In the last row the store
accepts only the first claim. Each worker must know whether **its own**
claim succeeded.

## Now lose a worker

```text
     First worker       r c [stops]
     Second worker                   R [already used]
     Dispatches         none
```

The last rule can limit the number of dispatches to one while leaving
the buyer with no delivery. Moving the write earlier changes which
failure is possible. It cannot resolve the carrier's actual state.

The claim has to survive the same losses as the permission it protects.
If another worker can restore an earlier “unused” copy, bypass the store
or send a request twice under the same claim, the last result no longer
applies. A carrier that enforces uniqueness at delivery can offer a
different contract. Choose the promise that the outside can really rely
on.
