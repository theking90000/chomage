# What is enough to restart the publisher?

[Design](../../README.md) / [Infrastructure example](README.md) / [First access](initial-access.md)

Now [remove the assumption](absence.md#compare-what-survives) that a
publisher image is available. The publisher has stopped.
A verified supervisor, its workload assignment,
working provider accounts and network routes survive. The team wants a
fresh read of the accepted source and then a new, uncached private image.
The team is deciding what must be available independently.

## Choose a particular arrangement

In this experiment a registry reader can fetch the publisher image and
the new application image. The source also contains an approved sealed
copy of registry access. A separately retained, still-authorized export
can recover both reader credentials. Its opener stays with the approved
holder.

```text
     I   verified publisher image already available
     A   usable artifact registry access
     G   usable Git source access
     E   independent sealed export of both credentials
     K   authorized opening capability for this scope

     A --------> I --------> publisher can run
     E + K ----> A and G
     running publisher + G ----> fresh source read
     fresh source read + K ----> A
     fresh source read + A ----> obtain selected uncached image
```

Assume a usable credential remains valid throughout the exercise.
The opening capability can be exercised independently of the stopped
publisher. Only the publisher can fetch the latest source selection here.

## Cross out anything redundant

Mark what survives, then follow any arrow whose entire left side is
marked. Repeat until nothing new can be marked. Remove a surviving input
and try again. A combination is minimal when every removal breaks the
goal.

| Goal | Minimal surviving combinations |
|---|---|
| Start the publisher | `I` or `A` or `E + K` |
| Read the source now | `I + G` or `A + G` or `E + K` |
| Obtain the new image | `I + G + K` or `A + G` or `E + K` |

For instance, `I + G` can read the source but cannot use its sealed
registry credential. `E` by itself is insufficient. `G + K` cannot
start the only process able to fetch the sealed credential it needs.

## Check the difference

Each input can survive or disappear. Of the 32 combinations, 12
include `G` and at least one of `A` or `I`. Eight include both `E`
and `K`. Three meet both descriptions, so 17 allow a fresh read.

Exactly two of those 17 lack both `A` and `K`. They have the image
and Git access, with or without the sealed export. That leaves 15
combinations able to fetch the new image. These counts describe the
possible cases, with no assumption that they are equally likely.

## What changes the result?

Losing the original disk invalidates `I`. If the registry uses separate
rights for different artifacts, split `A` and repeat the exercise. If the
export is stale or no longer permitted, remove that path. If an operator
must personally unlock `K`, any solution relying on it requires that
operator.

These combinations address availability in this one arrangement. Giving
one actor every credential might make more paths possible while violating
the team's limits. Check [who can exercise each power](indirect-access.md)
before selecting a path.
