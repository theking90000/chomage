# Can these changes really proceed independently?

[Design](../README.md) / [Composition](README.md)

A team wants two publishers to change independently. It has checked
yesterday's working catalog and tomorrow's intended catalog. Combine
one part of yesterday with one part of tomorrow. Would the team accept
either mixed result?

```text
     Catalog requiring matching editions

                             Price list
                             old      new
                   old       yes       no
     Manual
                   new        no      yes
```

Both complete choices are acceptable. Either mixed choice breaks the
team's promise. Two unrelated commits, two agents, a single process or
a single commit can all expose a mixed result if readers can observe
intermediate writes.

## Change what the reader observes

The manual and prices can still be **prepared** independently. Keep the
chosen pair stable until the catalog can offer both together. The
condition that needs coordination is visible selection. The two
publishers need no direct connection to each other.

Now consider choosing an edition and selecting a color scheme that
works with both editions.

```text
                             Color scheme
                             old      new
                   old       yes      yes
     Edition
                   new       yes      yes
```

If these choices affect no other shared condition, a missing color update
need not delay the edition. Demanding simultaneous publication would add
a failure the reader never required.

## What this test can miss

A valid combination of values says little about who may choose it, how
to get there or what a previous reader was promised. Repeat the test
for those decisions too.

Pairwise checks can miss a constraint involving more participants.
Consider three teams each requiring one worker at the same time. Any
two fit on a machine with two free slots. All three cannot. The
[shared capacity](reserve.md) is part of the composition even though
the teams never exchange a message.

Use an unacceptable mixed result to locate the narrow decision that
must stay together. [Change the boundary](cuts.md) before slowing down
every independent change.
