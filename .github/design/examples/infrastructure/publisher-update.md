# Can the publisher update itself?

[Design](../../README.md) / [Infrastructure example](README.md) / [Distributions](distributions.md)

A delegated publisher pulls application declarations while its original
installer is offline. The team also wants to change the publisher's own
release through the same repository. That second request introduces a
feedback loop.

```text
     Accepted application edits ----+
                                    v
                             [ Publisher ] ------> application requests
                                    |
                           its own release request
                                    v
                        [ Existing release owner ]
                                    |
                             running publisher
                                    |
                          reads the next edit
```

## How much autonomy is actually required?

**Routine applications only.** An independent owner establishes the
publisher's workload and access. The running publisher cannot replace
either. The team can disconnect that owner between changes to the
publisher if the supervisor can still repair the selected release.

**Publisher updates too.** Allow the publisher to submit an independently
approved release selection for its own workload. Keep the actual release
owner, admission limits, approved source and identity assignment outside
the publisher's control. Verify that changing the release cannot change
those limits indirectly. A normal application writer must not be able to
publish the code that decides what that writer may deploy.

**Recovery from a broken publisher.** Now break the only publisher's
ability to fetch. Commit a correction. Who can see it?

```text
        good correction in source ----X----> failed reader
                                                    |
                                 old request still present
                                                    |
                                      supervisor restarts
                                      the same broken release
```

The correction cannot repair that path by itself. A separate supervisor
with an authorized rollback policy might recover a verified compatible
release. An independent source reader might own this workload exclusively.
An operator may reestablish the missing input under a verified assignment.
Each answer has a different availability and maintenance cost.

## Test the replacement

Restart after the new request is visible but before the old process has
exited. Exclude obsolete writes, verify the approved code actually runs,
and observe a new ordinary application change. A passing health check that
never reads the source cannot establish the last condition.

Then lose both the publisher and the request used to start it. The
surviving environment must contain an independent way to reestablish at
least one missing condition. Apply [the same starting test](../../composition/start.md)
at this scale.

No new supervisor is implied by drawing this loop. If autonomous repair
of the publisher is unnecessary, removing its self-update permission may
be the smaller design.
