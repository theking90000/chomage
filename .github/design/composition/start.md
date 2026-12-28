# Can this composition start again?

[Design](../README.md) / [The publication environment](environment.md)

A running site can fetch its manual from an archive. The archive knows
where to find the accepted edition by consulting the site's public
directory. To begin serving, the directory requires a verified copy.

```text
  Directory entry ----> discover edition ----> fetch copy
       ^                                            |
       +----------- verify serving copy <-----------+
```

Suppose an intact archive holds editions A and B. Both were once
published. After a loss, nobody knows which one should be current.
The latest upload may be an abandoned draft.

## Start with the surviving observations

On paper, mark a fact only when someone can actually establish it from
facts already marked. Keep going while a new mark is possible. Assume
for this exercise that facts stay true once established.

```text
  Facts available together           Newly possible
  --------------------------------   -------------------------------
  archive bytes and read access      inspect A and B
  ...                                nothing identifies the selection
```

Changing the order of the participants cannot create a choice. Add an
independently preserved selection of A that is still valid for this
publication. Leave the other responsibilities unchanged.

```text
  archive bytes, read access, A      fetch the intended copy
  copy and verification ability      establish it serves A
  verified copy and naming rights    make the directory serve A
  directory and client access        read A through the familiar name
```

The preserved choice must have a known relation to acceptance. A backup
of yesterday's choice can meet an agreed recovery point. It cannot prove
that no new choice was accepted today.

## When a cycle is useful

A current publication can help locate a new copy. A retained copy can
repair a lost publication. Either can help the other when at least one
survives with sufficient evidence. Draw the loss of both before promising
recovery from it.

This exercise finds missing prerequisites. It cannot establish that the
participants keep making progress when facts expire, choices compete or
corrections undo one another. For those cases
[vary the timing](interleavings.md) and [trace the loop](feedback.md).
