# Maintain a recoverable point in time

[Design](../../README.md) / [Infrastructure example](README.md) / [Data and recovery](data.md)

A schedule describes when work is expected. The desired condition is
that an authorized replacement can recover a sufficiently recent,
consistent copy of the intended dataset after a specified failure.

```text
  Protection policy       Source dataset          Recovery store
          |                      |                       |
          +----------------------+-----------------------+
                                 v
                     Compare usable recovery points
                         |                    |
                Missing or too old      Enough evidence
                         |                    |
              Establish a new copy        No new copy
                         |
                  Verify independently
```

## Example policy for notes

Assume the operator accepts up to six hours of lost changes and chooses
a daily restore exercise. These are example requirements. The owner
chooses a schedule with enough margin for copying, verification and an
unavailable source.

At 14:00 UTC a job that finished at 13:55 might contain only data as
of 06:00. Its effective age is eight hours. Report a missed objective.
A recent successful process exit cannot make that copy fresh.

| Evidence | Decision it supports |
|---|---|
| Dataset and application version | Whether this copy belongs to the intended service and can be interpreted |
| Consistency method and effective source time | Which changes a restore can include |
| Complete copy and required predecessors | Whether the selected point can be reconstructed |
| Separate store and usable opening material | Whether the named failure can be survived |
| Successful isolated restore and application-level check | Whether the proposed recovery path has worked under the tested conditions |

Assess age and the latest verified restore separately. Testing yesterday's
copy cannot prove that today's copy is readable.

## An interrupted copy

Use the provider's observable artifact or operation identity. Discover
an in-progress attempt before starting another. An unverified partial
copy cannot satisfy the objective. If the original is still valid, retain
it while investigating a replacement. Bound retries and let other datasets
progress independently.

## Retention is an effect of its own

Prove which copies are owned, which are still required by dependent
recovery points and which policy applies now. A failed list cannot justify
pruning. Before a destructive cleanup, check for independent retention,
ongoing recovery and [required approval](confirmation.md). Limit the
authority of a producer that only needs to add backups.

If an existing tool already maintains this policy, let it perform the
copies. A useful additional observer might verify a [restore](restore.md)
from outside the same failure domain. Avoid a second scheduler for the
same copies.
