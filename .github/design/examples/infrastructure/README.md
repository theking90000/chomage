# A team operates its own infrastructure

[Design](../../README.md) / [Examples](../README.md) / [Same team, same loss](../team.md)

The team chooses a private repository, two existing machines, a shared
API and an ordinary chart. This is one candidate arrangement. Every
choice can change, including the need for any software from Chomage.

**Short tour.** [Start with the reader](whole.md). Inspect
[one placement](arrangement.md), [its interactions](arrangement-edges.md)
and [what happens when participants disappear](arrangement-loss.md).

```text
     Authorized edit                      Client reads a saved note
            |                                         ^
            v                                         |
     Accepted history                       Running application
            |                                         ^
            v                                         |
     Selected declarations -----> Owners maintain their effects
```

## Choose a question

| Question | Follow the case |
|---|---|
| Can an ordinary change install an app? | [One commit](notes.md), [different charts](profiles.md), [the automation target](coverage.md) |
| What if the computer is off? | [Disconnection](absence.md), [restart](first-pull.md), [self-update](publisher-update.md) |
| How can a dashboard supply a secret? | [Token import](credential-import.md), [custody](custody.md), [native consumption](application-secrets.md) |
| Can a release install a controller? | [New API](new-api.md), [first report](first-report.md), [assigned rights](access.md), [sharing](shared-api.md) |
| Would the team know it was working? | [Partial update](diagnosis.md), [repair](repair.md), [silence](silence.md) |
| Can the team start over? | [What survives](data.md), [rebuild](rebuild.md), [outside effects](../after-loss.md) |
| What could we remove? | [Existing tools only](../native/README.md), [comparison](../native/comparison.md), [earlier proposals](prior.md) |
| What still needs proof? | [Open questions](../unresolved.md), [first comparison](../trial.md) |

## Look up an interaction

An owner is accountable for an effect within a scope. A box can be a
person, an existing tool or a composition. Arrows name interactions.
They grant no authority and prescribe no startup sequence. **Open**
marks a decision or missing proof.

| Operator's concern | Relevant contracts and experiments |
|---|---|
| Publish an edit | [Authoring](authoring.md), [writer limits](writers.md), [Git publication](git.md), [checkout](checkout.md), [what the repository can prove](repository-boundary.md) |
| Change Git hosts | [Host requirements](git-host.md), [source transfer](move-source.md), [self-hosting](self-hosting.md) |
| Share observations | [Resources](resources.md), [temporary API](temporary-api.md), [trusted observations](observations.md) |
| Publish related inputs | [Definitions](definitions.md), [complete sets](publication.md), [broken input](partial.md), [activation](activation.md) |
| Limit powers | [Identity](identity.md), [sessions](session.md), [permission](permission.md), [delegation](delegation.md), [indirect access](indirect-access.md) |
| Check a decision | [Removing policy records](policy.md), [expiry](expiry.md), [confirmation](confirmation.md), [recovered history](history.md) |
| Manage credentials | [Versions](credentials.md), [creation](credential-creation.md), [publication](credential-publication.md), [rotation](credential-rotation.md) |
| Run a release | [Applications](applications.md), [requirements](requirements.md), [artifacts](artifacts.md), [release ownership](release.md), [updates](updates.md), [extensions](extensions.md) |
| Reach the application | [Client request](service.md), [DNS](names.md), [certificates](certificates.md), [traffic transfer](traffic.md) |
| Identify a machine | [Equipment](machines.md), [inventory alternatives](host-choice.md), [first contact](first-contact.md), [host access](host-access.md) |
| Verify the installation | [Boot evidence](host-proof.md), [correction](installation.md), [cluster membership](cluster.md) |
| Maintain a private path | [Network identities](private-network.md), [membership](membership.md), [topology](topology.md), [live changes](network-changes.md), [relay move](relay-move.md) |
| Delegate work | [Distributions](distributions.md), [first access](initial-access.md), [lifetimes](lifetime.md), [two targets](two-targets.md), [handover](handover.md) |
| Take over existing work | [Adoption](adoption.md), [ownership](ownership.md), [withdrawal](withdrawal.md) |
| Preserve data | [Storage](storage.md), [backup](backup.md), [restore](restore.md), [retirement](retirement.md) |

## Review one design choice

Compare the [operator's scenarios](outcomes.md) with the
[project objectives](../../../../AGENT.md#philosophy). Pick
[one loop](agent.md) in [its own environment](environment.md).
Trace [ownership](ownership.md), [interactions](composition.md) and
[what can still progress](progress.md).

Change [one input](changes.md), remove [the runtime](execution.md)
or [another proposed component](deletion-test.md). After a choice is
made, check for [implementation drift](drift.md).
