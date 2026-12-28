# The smallest comparison that could change the design

[Design](../README.md) / [The team's test](team.md) / [Feasibility](assessment.md)

Choose a disposable target with independently verified identity, a
compatible release owner, an isolated database, protected test inputs
and a name the team can safely use. Count who established those conditions.
This trial deliberately leaves provisioning untested.

```text
  Same team selection                  Same external checks

    r41 ---> [ arrangement under test ] ---> read N-1000, save a note
                         |
                  replace one part
                         |
    r41 ---> [ changed arrangement    ] ---> read the same note
```

## Try to disprove the simple arrangement

Use the [shared inputs](team.md#use-identical-inputs). Begin with existing
tools. Keep the original computer off during the application checks.

| Intervention | Required observation | Finding that changes the design |
|---|---|---|
| Let the release owner act before the credential appears | It waits for the correct binding. No new database or password is invented. | The chart creates its own secret, competing with the planned owner. |
| Substitute an empty test database | The existing note is missing. The owner withholds exposure. | A check that only writes and reads a new note still reports success. |
| Drop the reply after a change | Another observation recognizes the match. | The provider cannot distinguish success from a missing effect. |
| Change an owned field and an unrelated field | The first is repaired. The second survives. | The writer replaces the whole object. |
| Offer a candidate using an unrelated credential | The effective access is withheld. The working service is preserved. | An ordinary release writer controls a more powerful identity. |
| Restart and select `r42` | The new release uses the same database. The test note survives. | An earlier session, hidden cache or person is required. |

Use controlled test data. A failed isolation check ends the affected
exercise. No real user data, account or destructive operation is needed.

## Now change one participant

Replace the authoring route while leaving source acceptance and actual
effects unchanged. Then, on an independent copy of the trial environment,
replace one publisher or native binding owner. Preserve access limits,
failure cases and client observations. Never give two experimental
writers overlapping authority on the same live target.

A replacement that needs edits to unrelated owners has exposed a hidden
dependency. An equally capable replacement that removes a service or
privileged account offers a concrete simplification.

## Record the result in ordinary language

Which observation changed? Who could establish it? How much preparation
did the operator need? What new state or access must survive replacement?
Which other participants had to change?

A passing trial justifies that arrangement for this case. It cannot
establish [broad application coverage](infrastructure/coverage.md),
[machine continuity](infrastructure/first-contact.md) or
[recovery after a total loss](after-loss.md). Test those claims separately.

The strongest substitution test is to [remove every Chomage-specific
component](exit.md) and keep the service operating.
