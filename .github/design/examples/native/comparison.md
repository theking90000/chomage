# What would extra software buy the team?

[Design](../../README.md) / [Existing tools](README.md) / [Same test](../team.md)

Compare the two proposals at the place where their behavior might
differ. The existence of a new declaration, agent or process counts only
when it changes what a participant can reliably do.

```text
    Observed gap ----> Can a current owner already satisfy it?
                              |                    |
                             yes                   no
                              |                    |
                        use that owner       what fact or effect
                                             is actually missing?
```

| Need | Existing owner | Candidate addition | What gap would justify it? |
|---|---|---|---|
| Identify equipment | Host inventory | [Machine](../infrastructure/host-choice.md) | Independent consumers need an assignment the inventory cannot supply. |
| Reach a host | Host manager | [Private members and routes](../infrastructure/private-network.md) | The manager lacks a permitted route. The proposed one can be established independently. |
| Share observations | Native discovery | [Common API](../infrastructure/resources.md) | Participants lack a current fact they can trust and exchange within their access limits. |
| Protect a provider token | Existing store or encrypted declaration | [Sealed Key](../infrastructure/credentials.md) | Existing custody fails the import, isolation or recovery test. The proposed binding passes it. |
| Configure the chart | Release owner | [Translation](../infrastructure/requirements.md) | A recurring choice depends on changing observations that a static edit cannot express. |
| Restore data | Native restore owner | [Control of exposure](../infrastructure/traffic.md) | An empty replacement could accept writes. The proposed owner can actually prevent them. |

## Which to try first?

Check whether the candidate can supply the missing fact at all. For
example, a shared machine name can express an assignment. The real
host still needs [independent identification](../infrastructure/first-contact.md).

Start with existing tools for one fully observable release. Keep them if
they pass, including interruption, restricted writes and loss. This is a
choice of experiment. It does not settle the architecture.

If a test fails, preserve the input, the observation and the effect that
went wrong. Remove the failing assumption, narrow its scope or replace
the relevant participant. Re-run the same test. A richer proposal owes
both a passing result and a description of its additional maintenance
burden.

**Unresolved.** Neither proposal identifies a tested product combination
that passes every row. The [larger example](../infrastructure/README.md)
explores the obligations in detail. It inherits the same burden of proof.
