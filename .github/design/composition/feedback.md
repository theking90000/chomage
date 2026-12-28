# When independent corrections keep undoing each other

[Design](../README.md) / [Composition](README.md)

Two sites can serve the same request. The operator wants exactly one
to serve it. Each site owns only its own switch. Both run the same rule.

```text
      If the other site is idle, serve.
      If the other site is serving, stand down.

      +------ sees B's switch --------+
      v                               |
   [ Site A ]                      [ Site B ]
      |                               ^
      +------ sees A's switch --------+
```

Nobody writes a neighbor's switch. Both run regularly. Every observation
can be accurate at the instant it is made. Now vary the timing.

## Compute one round

Write `10` for A serving and B idle. Each site observes once and sets its
switch once if necessary. A column shows the result after both have acted.

| Before | A finishes before B observes | B finishes before A observes | Both observe before either acts |
|---|---|---|---|
| `00` | `10` | `01` | `11` |
| `01` | `01` | `01` | `01` |
| `10` | `10` | `10` | `10` |
| `11` | `01` | `10` | `00` |

For example, start at `11`. If A acts first it sees B serving and
stands down. B then sees an idle A and keeps serving. If both observe
first, each sees the other serving and both stand down.

```text
      both idle ---> both serve ---> both idle ---> ...
          00             11              00
```

The two right answers are stable. Nothing prevents the last column
from repeating forever. Even one visit to `11` can be unacceptable for
a request that must have a single effect.

## Redraw the connection

If both sites can safely answer, remove the exclusivity requirement and
let both serve independently. If the underlying target already selects a
single valid destination, each site can offer capacity to that target.
It owns selection and excludes obsolete choices at the point of use.

If exclusive action is essential and neither site can observe or enforce
a shared choice, the example cannot promise safe autonomous takeover.
Changing the retry interval may hide the symptom in a demonstration.

One writer per switch makes the local rules easy to understand. It leaves
the relationship between the switches unowned. Look for the smallest
boundary within which someone can actually maintain that relationship.

Compare [corrections that preserve one another](convergence.md) and see
[what can happen during transfer](interleavings.md#a-writer-overlaps-a-transfer).
For a loop limited by the outside world, [try a queue under quota](capacity.md).
