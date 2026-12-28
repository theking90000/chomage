# What if the whole never stops changing?

[Design](../README.md) / [Composition](README.md)

A manual takes 90 seconds to copy and verify. The team has selected
edition B. Its display color can change independently. A new color is
accepted every 60 seconds. Both choices share a revision.

```text
     Seconds          0          60          120          180
     Manual           B           B            B            B
     Color           blue       green         red          blue
     Revision        20          21           22           23

     First copy      |----------------> finishes at 90
     Next copy                        |------------------> finishes at 180
```

Assume the publisher discards every completed copy if the overall
revision changed during the work. Every 90-second attempt overlaps at
least one new revision. The manual never appears, although its contents
and the right to publish them never change.

The two owners can be individually responsive. Their interaction has
made one participant's progress depend on the other's silence.

## Keep the work that still means the same thing

The copy owner can establish which exact bytes it verified and where
they remain available. On a new revision the publisher still needs to
check what the team currently requests and whether publication is still
permitted. If those checks still identify the same retained copy, it
can reuse the verified work. Color can change on its own.

```text
     Current verified selection ----+
                                    +----> may publish this copy now?
     Evidence about retained copy --+
```

The comparison needs to finish under the actual timing conditions.
Moving an expensive step out of the changing comparison can help.
If every decision still requires an indefinitely stable global revision,
the problem remains.

## Now make the color matter

Suppose the publisher renders colored illustrations into the manual.
The exact bytes now depend on the color. Reusing the earlier result as
if it reflected the latest choice would be wrong. The team could agree
to publish completed editions with a visible delay, render the color
separately or limit how often a new edition is accepted.

If publication approval is specific to a revision, it must also be
reestablished even for identical bytes. Work can be reused only for
what its evidence actually establishes.

See [which choices may vary independently](independence.md) and
[why a stable input can matter to convergence](convergence.md).
