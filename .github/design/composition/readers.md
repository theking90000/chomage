# Who still relies on the old answer?

[Design](../README.md) / [Publication example](inside.md)

A reader asks where to find edition A. While the answer is in flight,
the publisher switches the name to edition B and removes A. Every
individual write may have succeeded. The reader still fails.

```text
  Time       Reader              Directory             Copies
    |
    |        asks for address
    |        receives A          points to A           A available
    |                            switches to B         A and B available
    |                                                  A removed
    v        reads A --------------------------------> missing
```

The old answer is an outstanding obligation. It can outlive the fact that
originally justified it. Decide which party carries that obligation.

## Choose a promise that can be kept

| Reader's contract | Obligation of the composition |
|---|---|
| A reader can retry from the beginning | A failed lookup can lead to a fresh resolution. Retrying must not repeat an irreversible operation. |
| A returned address remains usable for a bounded interval | Retain that edition through the last permitted use, including propagation and clock uncertainty. |
| A reader can hold an edition until it releases it | Track valid outstanding holders or keep the edition available. Loss of a reader's acknowledgment is ambiguous. |
| Anyone can use any old address indefinitely | Retaining or forwarding those addresses becomes part of the promised service. |

A timer chosen for convenience proves none of these. If no one can
establish the lifetime of an answer and the reader cannot retry, the
composition cannot justify removal. [Account for every delay](time.md)
when deciding how much of a bounded promise remains.

## Try changing the order

```text
  Copy B observable --> Stop giving out A ---+
                                             +--> May retire A
  All outstanding uses of A have ended ------+
```

Check both conditions together. An empty set of readers observed before
the switch cannot exclude a final reader arriving during it.
The lines describe logical prerequisites. An independent retirement
owner can run first, observe that A is still needed and leave it alone.
An independent directory owner can run last, find B already available
and adopt it. No one needs to remember a workflow step.

After a crash, inspect actual copies, the current selection and evidence
about outstanding readers. Treat an unresolved use as a reason to retain
the copy. The external requirement determines whether lack of cleanup
is merely costly or itself a violation that must be reported.

[Try all ten orders](interleavings.md#a-reader-overlaps-a-publication)
for one publisher and one reader.
