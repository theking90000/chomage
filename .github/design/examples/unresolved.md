# What is still unproven?

[Design](../README.md) / [Examples](README.md) / [Feasibility](assessment.md)

Pick a promise the team wants to make. The relevant question is which
interaction could prevent it. An unanswered question about an optional
component need not block an arrangement that does not use it.

```text
     Desired outcome
            |
     Find the missing evidence
            |
            +---- available from an existing owner ----> verify it
            +---- unnecessary after a substitution ----> retest the outcome
            +---- still missing -----------------------> limit this promise
```

## For the first ordinary release

| Before claiming | Demonstrate with the chosen tools |
|---|---|
| The authorized change arrived | Identify the [selected content](infrastructure/artifacts.md), the [effective decision](infrastructure/activation.md) and what actually runs. |
| A credential reached only its intended users | Identify every effective holder. Verify the [native binding](infrastructure/application-secrets.md) and a replacement session. |
| Clients can rely on the public name | Check the actual route, data and [renewed identity](infrastructure/certificates.md) from the intended audience. |
| Work continues without the original computer | Reacquire access after a restart. Establish whether [another target owner](infrastructure/two-targets.md) is still needed. |

## If the team adds another obligation

| Additional promise | Unresolved evidence |
|---|---|
| Share state between independent agents | The [API's protected facts](infrastructure/resources.md) and [completeness](infrastructure/publication.md) of the relevant selection |
| Manage separate network members | Who selects the [whole network](infrastructure/membership.md) and excludes late changes |
| Generate a new secret | [One durable selection](infrastructure/credential-creation.md) under concurrent attempts and a lost reply |
| Delegate more powers | Who can [enforce the limits](infrastructure/permission.md) and establish the [exact requested rights](infrastructure/access.md) |
| Admit new software interfaces | Which owner can [evolve the definition](infrastructure/definitions.md) without breaking existing users |
| Bring existing equipment under control | [Host continuity](infrastructure/first-contact.md), [real access limits](infrastructure/host-access.md) and, for destruction, [current single-use consent](infrastructure/confirmation.md) |
| Form or replace a cluster | [One effective host configuration](infrastructure/cluster.md) and evidence of the [surviving installation](native/hosts.md) |
| Recover after total loss | A demonstration with the [surviving material](infrastructure/rebuild.md), including [current outside decisions](after-loss.md) |

The two [competing proposals](native/comparison.md) are still proposals.
None of the calculations about order, timing or survival verifies an
actual product combination. The [first trial](trial.md) explains what
could provide that evidence without adopting the entire design.

Even a successful trial covers only the application and conditions
tested. The [98% automation target](infrastructure/coverage.md) remains
unmeasured. To assess it, keep the same starting conditions and count
the applications that need an integration, extra input or approval too.
