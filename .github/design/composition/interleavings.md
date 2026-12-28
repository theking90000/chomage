# What if neither party runs first?

[Design](../README.md) / [Composition](README.md)

An address that once worked can fail a reader. A writer that once had
permission can still affect a target. Both failures occur even if all
participants finish their own work exactly once.

## A reader overlaps a publication

Start with edition A available and selected. Use one reader, one publisher
and instantaneous operations. Preserve the order on each line. Try every
way of inserting the bottom line into the top one.

```text
    M  make B available ---> S  switch to B ---> D  delete A
    R  resolve the name ---> U  use the returned address
```

There are ten orders. Two lose the copy the reader needs.

```text
    R M S D U     reader received A before B was ready
    M R S D U     reader received A while B was ready
      ^     ^
      |     +---- use happens after A is gone
      +---------- the reader still got A
```

The dangerous interval starts when the reader takes an answer and ends
when it releases it. If taking the answer also protects the copy until
release, deletion must wait in exactly those two orders. This addresses
the missing copy. A reader that disappears can still prevent cleanup.

Recording the reader *after* handing out the address reintroduces the
race. See [what a real reader can promise](readers.md).

## A writer overlaps a transfer

A and B publish to the same entry. A reads while assigned. The assignment
switches to B. B reads after the switch. Each attempts one write after
its own read. Changing assignment leaves the entry's version unchanged.

```text
    a  A reads ---> T  transfer ---> b  B reads ---> B  B writes
    |
    +-------------> A  A writes
```

Which orders admit an obsolete write by A? Assume each accepted write
changes the version and each check at the target is atomic with the write.

| Order | Check assignment at read only | Also compare entry version at write | Also check assignment at write |
|---|---|---|---|
| `a A T b B` | No | No | No |
| `a T A b B` | Yes | Yes | No |
| `a T b A B` | Yes | Yes | No |
| `a T b B A` | Yes | No | No |

In the third row, comparing the version can reject the **new** writer
while accepting the **old** one. A current entry and a current assignment
are different facts. A target that changes the protected entry version on
every transfer can combine those checks.

These counts describe the stated orders, with no retries, clock failures or
second transfer. They establish possible failures, never their frequency.
If the real participants have different guarantees, redraw the orders.
