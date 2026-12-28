# What would Chomage contribute if it shipped no new program?

[Design](../README.md) / [Composition](README.md)

A team already owns a service supervisor and a directory. Today, whenever
a service moves, someone looks up the new address, checks that the
replacement is usable, edits the directory and keeps the previous address
alive while clients switch.

```text
     Supervisor ----> person checks and copies ----> directory

     Supervisor -------- verified destination ------> directory
```

Assume the two tools can already exchange that exact observation and
respect the lifetime of earlier answers. An operator could use a tested
arrangement of those tools. It would explain the required starting
conditions, how to make the connection and how to verify the result
after an interruption. The recurring manual intervention disappears.
That would be a useful contribution even with no new program to run.

## When a smaller tool helps

Suppose teams repeatedly make mistakes entering the same service name
and access limits in both tools. A single authoring aid could prepare
their native declarations together. If the choice changes only when
the operator edits it, the aid can finish after the edit. The field
owners remain the same.

## When a continuing owner helps

Suppose instead the destination changes while nobody is present and
the directory cannot follow it directly. The missing work is to keep
one authorized name pointed at an eligible destination while honoring
old answers. Test whether another existing owner can do that. If none
can, this is a concrete case for an autonomous participant.

It should be possible to explain that participant without knowing how
the entire installation runs. It should also be possible to remove it
again when the other tools can meet the same promise themselves.

## Count the work left behind

A shorter program can still leave the team synchronizing two policies by
hand, renewing credentials on a laptop or repairing an undocumented
dependency after a failure. Compare the work the operator must repeat
with the decisions the [maintainer has to keep consistent](maintenance.md).

A drawing alone does not establish that the arrangement works. The value
of a proposed composition depends on demonstrating its behavior and
being precise about where the demonstration stops.
