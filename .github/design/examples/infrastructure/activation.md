# When does a change start governing an effect?

[Design](../../README.md) / [Infrastructure example](README.md) / [Publication](publication.md)

An editor learns that a commit was accepted. An installation learns about
it only after a pull. The destination holding a provider record may learn
nothing about either. Ask when a previous decision must cease to have
effect.

```text
    Source             Publisher            Consumer             Target

    accepts r7 ------> verifies r7 -------> reads r7
                                                  \
    accepts r8                                     +-----------> r7 write?
                       discovers r8
```

In one world `r8` revokes a permission. In another no `r8` exists. At the
moment of the write the target and consumer have identical evidence in
both worlds. If the required decisions differ, this arrangement cannot
meet the requirement.

## Different promises for different effects

| Required behavior | Who can establish it? |
|---|---|
| An already running service may continue while the source is unreachable | The service owner, within an explicitly valid selection and its limits |
| A later activated choice at this target must exclude every older write | A target enforcing the current assignment and accepted choice at the effect, or an equivalent exclusive writer |
| A prohibition must take effect at the instant a source accepts it | A boundary coupling acceptance and enforcement for that operation |
| An installation may lag for an agreed interval | A verifier with trustworthy freshness evidence, a defined bound and enforcement when the bound expires |

A second source read can reduce the interval of uncertainty. Another
change can still arrive immediately afterwards. If immediate revocation
is essential, keep the decision at an authority that can enforce it,
change when acceptance is acknowledged or withhold the affected power.

## Pick the smallest unit that has to agree

For a private network, membership and route selection can be one unit.
For two unrelated applications, separate publication may preserve useful
progress. A single repository does not imply a single indivisible release.

Suppose another application receives a new commit every minute while
verifying the `notes` artifacts takes longer. Discarding all verified
work whenever the branch advances can [prevent every release](../../composition/churn.md).
Reuse a result only when its full inputs still match. Include shared
values, dependencies and applicable policy. Recheck the authority for
the current selection even if its artifact bytes have not changed.

The publisher might stage a complete independent selection and the target
might atomically choose it. An alternative is to publish individual
declarations, withhold dependent changes until the exact set is verified
and recheck the protected selection at the effect. Compare
[twenty overlapping publication orders](../../composition/editions.md).

**Open for the infrastructure trial.** Identify the authoritative choice
for each protected operation and the actual target behavior on an obsolete
request. Distinguish a source revision, a decision to activate it and a
verified external result in the [operator's view](diagnosis.md).
