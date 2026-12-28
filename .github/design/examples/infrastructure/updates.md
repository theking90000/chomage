# Update a release through the ordinary publication path

[Design](../../README.md) / [Infrastructure example](README.md) / [Applications](applications.md)

A policy allows the newest approved patch of `notes` in the `1.4` series.
An updater can propose a new revision. The writer and the installation
owners still enforce the same limits as for any other edit.

```text
  Registry observations + update policy + current selection
                              |
                              v
                   Eligible candidate?
                    /                \
                  no                 yes
                  |                   |
            explain or wait    Validate complete difference
                                      |
                              Publish accepted change
                                      |
                                  Git pulls
                                      |
                               Release owner
                                      |
                        Observe adoption and health
```

## One decision in detail

The source selects `1.4.0` with verified content. A registry advertises
`1.4.1` and `1.5.0`. Only the former matches the policy. Before proposing
it, verify the release identity and the actual difference in dependencies,
permissions, data migrations and exposed endpoints. A patch label alone
cannot establish that a database migration is reversible.

If the policy permits notifications only, publish a bounded observation
about the eligible candidate. If it permits publication, submit the
change against the expected source revision. The writer's privilege is
limited to the intended selection. It cannot expand the policy authorizing
the change. An operator editing concurrently invalidates the old comparison.

## Avoid a loop between writers

One owner selects the desired version. If Git records an exact selection,
runtime discovery of a newer available version is an input to a proposal.
Letting a second controller follow a moving tag independently would leave
the two agents with different answers to the same question.

If the candidate is already selected, inspect actual adoption before
proposing another change. A release that repeatedly fails must produce a
stable explanation. Repeated commits of identical intent create no progress.

## Rollback is another change

A rollback requires a known usable artifact, compatible data and current
permission. Reverting a chart selection cannot undo an incompatible schema
write. If data has changed, establish its recovery path before selecting
an older consumer. Verify the behavior clients observe after the change.

If an automatic rollback policy is chosen, bind it to a particular failed
selection and prevent immediate reselection of that same failure under
unchanged evidence. Keep that decision observable across restarts.

See [artifact selection](artifacts.md) and [ownership](ownership.md).
Then [update the publisher itself](publisher-update.md) and try losing
the only reader of the correction.
