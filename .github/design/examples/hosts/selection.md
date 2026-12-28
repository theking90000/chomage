# Change who publishes the selection

[Design](../../README.md) / [Two machines](README.md)

The host supervisor follows the package service's accepted release. Now
the team wants to review every change in a private repository. Which
participants must change?

```text
  Earlier
      Authorized editor -------> native release selection
                                            |
                                     Host supervisor

  Proposed
      Editor or bot -----------> accepted repository change
                                            |
                                  selection publisher
                                            |
                                 native release selection
                                            |
                                     Host supervisor
```

The selection publisher maintains the exact choice for one approved
package and destination. It compares the accepted source to the current
selection, corrects the difference under its limited assignment and
observes the result. If the package service can already follow that
source, use that ability.

The old direct writer must cease competing for the selection. If the
publisher or repository becomes unavailable, an already selected release
may keep serving under its current agreement. The team can see which
revision was accepted and which selection is actually in force.

The application and database retain their contracts. The host can keep
using its native subscription. There is still no need for a common API
for every participant.

## What did the additional interaction buy?

The team gained a common authoring path for release changes. It also took
on source access, publication authority and the delay between acceptance
and activation. A separate editor can prepare the same approved change
without receiving deployment credentials.

This changes **only** the package selection. To claim that one repository
defines the entire installation, account separately for host configuration,
database intent, access assignments and backup policy. If the package is
available only as a cluster chart, this composition cannot run it as
described. The [larger trial](../team.md) explicitly asks for those
additional outcomes.

A single successful substitution can leave most of the system unchanged
and still fall short of the entire product ambition.
