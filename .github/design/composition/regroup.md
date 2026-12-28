# Can we draw the boxes differently?

[Design](../README.md) / [Composition](README.md)

A source selects an edition. A publisher maintains its copy. A directory
maintains the link for readers. A maintainer would like to replace the
source and publisher together. A different maintainer wants the directory
to come with the publisher.

```text
                  A                  B                    C
              Selection -----> Publication ---------> Directory
                       edition          retained address

   One view   [ Selection + Publication ] ---------> [ Directory ]
                                         address

   Another    [ Selection ] ---------> [ Publication + Directory ]
                             edition
```

Both views describe the same interactions as long as drawing the box
changes nothing about the participants. In the first view the outer
connection promises an address. In the second it promises an edition.
The internal connection still has to work in either case.

## Try changing the actual arrangement

Suppose the first two participants now run under one identity and the
publisher can change which edition counts as accepted. A team that relied
on independent approval has lost a property. A reader might still get
exactly the same address during a demonstration.

Suppose the publisher and directory now share a lifetime. Restarting a
copy job takes the directory offline. If the reader needs to look up
the previous edition throughout a failed update, this arrangement also
changes the promise.

## A sharper test for the new boundary

Imagine losing everything inside the box. Can the replacement distinguish
the team's choice, the copies it is responsible for and the answers that
readers still hold? Which outside party must do something differently?
Now lose everything outside the box. Which of its promises can it still
keep, and for how long?

A useful way of grouping responsibilities may suggest what to run
together. It says little by itself about who should share credentials,
a restart, a data store or a release. Keep those decisions explicit.

Try the [same substitution](substitution.md) at both boundaries. Compare
which part of the arrangement a reader, operator or maintainer has to
understand in order to accept the change.
