# Can two correct publications produce a bad catalog?

[Design](../README.md) / [Catalog](convergence.md)

Edition 0 is current. The team accepts edition 1, then edition 2.
Publication of 1 is still in progress when work on 2 starts.
Both attempts belong to the same publication owner.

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
