# Worked composition with a Git-backed infrastructure

[Design index](../../README.md) / [Examples](../README.md)

**Short tour.** [Start with the reader](whole.md). Inspect
[one complete arrangement](arrangement.md), [its interactions](arrangement-edges.md)
and [what happens when participants disappear](arrangement-loss.md).

Suppose a team chooses a private repository, a shared API, some managed
machines and an ordinary chart. Explore the resulting obligations **if
those choices are made**. Every substitution is open, including the
publisher, the API, the native tools and the set of agents. The pages
below explore one installation from different points of view.

[Give the same team only existing tools](../native/README.md) and
[compare the results that would matter](../native/comparison.md).
[Reconsider earlier proposals](prior.md) against the same expectations.
See [how an implementation can drift](drift.md) after a contract is chosen.

```text
   Approved editor or automation            Independent observers
                |                                       ^
                v                                       |
         Accepted history                               |
                |                                       |
            Publication                        Observed behavior
                |                                       ^
                v                                       |
     Selected declarations -----> Existing owners ------+
```

Follow the [operator's scenarios](outcomes.md), or pick a single change
and ask [who should notice it](changes.md). For a maintainer, start with
[one feedback loop](agent.md) in [its own environment](environment.md).
Compare [execution and information flow](composition.md). Then
[try deleting the proposed software](deletion-test.md).

## Follow a declaration

| Question | Read |
|---|---|
| Where does an edit become intent? | [Git publication](git.md) |
| Can the team change Git hosts? | [Host requirements](git-host.md) and [repository transfer](move-source.md) |
| What can a trusted checkout establish by itself? | [Repository boundary](repository-boundary.md) |
| Is a writer a single participant? | [Inside the writer](authoring.md) |
| Who reads the selected documents and maintains the target? | [Checkout and publication](checkout.md) |
| What does the shared API owner promise? | [Resources](resources.md) |
| How can several agents use a consistent revision? | [Complete sets](publication.md) |
| When does a new decision take effect? | [Activation and delay](activation.md) |
| Who writes which parts of an object? | [Ownership](ownership.md) |
| What happens to an absent declaration? | [Withdrawal](withdrawal.md) |
| Who maintains new kinds and versions? | [Definitions](definitions.md) |

## Follow a privileged effect

| Question | Read |
|---|---|
| Which actor is actually involved? | [Identity](identity.md) |
| Should unlocking an identity require a reconciler? | [Sessions and renewal](session.md) |
| What makes this particular change permissible? | [Conditions on an effect](permission.md) |
| Is a separate policy, grant or relationship needed? | [Try removing all three](policy.md) |
| Can a writer act indirectly through another agent? | [Indirect access](indirect-access.md) |
| What powers move with a job? | [Delegation](delegation.md) |
| Which rights should actually exist? | [Access](access.md) |
| Can a right expire during an outage? | [Enforcement at the deadline](expiry.md) |
| What if an irreversible operation is interrupted? | [Confirmation](confirmation.md) |
| Can a recovered decision be used again? | [Two possible histories](history.md) |

## Follow a credential

| Question | Read |
|---|---|
| What does a reference select? | [Credentials](credentials.md) |
| How can a dashboard supply an existing token? | [Import from an editor](credential-import.md) |
| How can an application obtain a new secret unattended? | [Creation under contention](credential-creation.md) |
| Can the producer publish a generated version to Git? | [One bounded edit](credential-publication.md) |
| Who opens the material? | [Custody choices](custody.md) |
| What if the application knows nothing about Chomage? | [Native secret consumption](application-secrets.md) |
| When is the old access really gone? | [Rotation](credential-rotation.md) |

## Run ordinary applications

Start with [the application contract](applications.md) and follow [one
commit to a saved note](notes.md). The design covers [requirements](requirements.md),
[artifact selection](artifacts.md), [native releases](release.md),
[extensions](extensions.md) and [updates](updates.md).
Test [a release introducing a new API](new-api.md), ask
[whether its first report can appear](first-report.md), compare
[different application needs](profiles.md) and [measure what one
submission can achieve](coverage.md).

## Establish capacity

Start with [existing machines](machines.md). Check [first contact](first-contact.md),
[host access](host-access.md), [network identities](private-network.md)
and [installation evidence](installation.md). Test [live route changes](network-changes.md),
[a difficult relay move](relay-move.md) and [cluster formation](cluster.md) separately.

Try changing [how membership is published](membership.md) or
[removing topology publication](topology.md) entirely.

## Change the arrangement of agents

[Distributions](distributions.md) describe who participates. Inspect
[first access](initial-access.md), [the first private pull](first-pull.md),
[child lifetimes](lifetime.md),
[interactions across targets](two-targets.md) and [ownership handover](handover.md).
Use [feedback and progress](progress.md) to explain why an arrangement
settles or stalls. Try [removing the common runtime](execution.md) and
[disconnecting the original computer](absence.md). What happens when
[a publisher updates its own release](publisher-update.md)?

## Reach an application

Follow a [client request](service.md) through [DNS](names.md),
[certificate adoption](certificates.md) and a [traffic move](traffic.md).
The private path for machine management is a separate condition.

## Explain a result

Read [what an operator sees during a partial update](diagnosis.md).
Then [remove one working condition](repair.md) without a new edit.
Distinguish a service that works now from a publisher that can still
repair it. [Silence](silence.md) can mean several things.

## Keep a user's data

Start with [what has to survive](data.md). Follow a dataset from its
[storage binding](storage.md) to a [usable backup](backup.md). Check a
[restore](restore.md) and a [complete rebuild](rebuild.md) independently.
Try [retiring the application](retirement.md) while retaining the data.

## How to read the designs

An **owner** is responsible for a specific effect within a scope. A name
in a diagram can stand for an existing tool, a person, a small reconciler
or an entire composition. An arrow names an interaction. Its direction
alone gives no authority and imposes no startup order.

Examples use synthetic names. They describe contracts to assess. A box
does not commit the project to a package, service or CRD. A question marked
**Open** identifies a decision or missing proof that matters to the outcome.

The [operator and maintainer objectives](../../../../AGENT.md#philosophy)
give this example its acceptance criteria. These pages describe a
candidate design, including conditions still awaiting a credible owner.
An existing implementation earns no presumption of suitability.
