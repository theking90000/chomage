# Can two correct publications produce a bad catalog?

[Design](../README.md) / [Catalog](convergence.md)

Edition 0 is current. The team accepts edition 1, then edition 2.
Both publication attempts are pending before the first modeled write.
They belong to the same publication owner.

```text
     a   write manual 1   -> b   write prices 1   -> c   announce 1
     A   write manual 2   -> B   write prices 2   -> C   announce 2
```

Assume every operation finishes once, in order on its line. Each write
is individually atomic. Only the announcements can be refused, according
to the rule below. Pick any three of six slots for the first line. Fill
the other slots with the second line. There are twenty possible orders.

## A schedule worth drawing

Keep one mutable copy of each document. Reject an announcement older
than the current announcement. Read the digits as manual, prices, then
announced edition.

```text
           A       B       a       b       C       c
   000 --> 200 --> 220 --> 120 --> 110 --> 112 --> 112
                                             ^       ^
                                      announce 2   refuse 1
```

Edition 2 wins the announcement. Both files contain edition 1. Nothing
failed at the storage layer.

## Now vary two decisions independently

Keep either a single mutable pair or a separate immutable pair per
edition. Allow either announcement to replace the current one, or
atomically reject backward changes. For separate editions a reader
selects once and reads only that edition. Keep all copies available.

| Storage | Announcement | Final files disagree with announcement | Announcement goes backward at some point |
|---|---|---:|---:|
| One mutable pair | Unconditional | 10 of 20 | 10 of 20 |
| One mutable pair | Reject older | 13 of 20 | 0 of 20 |
| Separate editions | Unconditional | 0 of 20 | 10 of 20 |
| Separate editions | Reject older | 0 of 20 | 0 of 20 |

The columns measure different failures. In the first row the files
can agree perfectly with an obsolete announcement. The counts describe
the possible orders in this model. They say nothing about how often
a particular installation encounters them.

## Check the surprising row by hand

If older announcements are rejected, the final announcement is always
2. Both mutable files contain 2 only if `A` follows `a` and `B` follows
`b`. Exactly seven of the orders meet both conditions.

```text
    Last attempt announces 2        abcABC   abAcBC   abABcC   aAbcBC   aAbBcC
    Last attempt announces 1        abABCc   aAbBCc
```

The other thirteen orders leave at least one file behind. With
unconditional announcements, only the first five orders finish with
both files and the announcement at 2. Exchanging lower and upper case
gives five more orders that finish entirely at 1.

## What to take away

Coherence of the selected content and freshness of the selection are two
different obligations. With immutable editions, a successful announcement
selects a complete pair. With an ordered authority for the selection,
late work cannot move it backward.

One writer serializing both changes to a single atomic record could satisfy
both obligations more simply. If readers verify an exact pair before use,
they may also refuse a mismatch, at the cost of availability. The example
does not require a separate inventory service.

An intentional return to older content can be a new choice with a newer
decision identity. Publication numbers in this exercise reflect the order
of accepted decisions. Arbitrary names and wall-clock readings cannot
supply that order by themselves.
