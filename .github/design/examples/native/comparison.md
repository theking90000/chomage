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

| Need | Existing tools alone | Proposed additional contract | What could decide |
|---|---|---|---|
| Identify equipment | Use the host manager's verified inventory | [Machine declaration](../infrastructure/machines.md) shared across consumers | Two consumers need the same selection and cannot rely directly on the existing inventory. Neither option proves physical identity by itself. |
| Connect before a cluster exists | Use the manager's own path | [Explicit network members](../infrastructure/private-network.md) and a selected route | An intended actor has no suitable path and can establish the proposed one independently. |
| Share observations across independent tools | Use native discovery and target objects | [Serve a common set of resources](../infrastructure/resources.md) where needed | Several participants need the same current facts and the native interface cannot supply them under the required limits. |
| Protect a provider token | Use a compatible encrypted declaration or a custodian | [A sealed Key](../infrastructure/credentials.md) with an approved binding | An existing option fails the editor, isolation or recovery test and the proposed one can pass it. |
| Install the chart | Use existing release and workload owners | [A translation owner](../infrastructure/requirements.md) where choices depend on changing evidence | A needed transformation repeats across applications and cannot be expressed as a stable edit. |
| Restore data | Use a native backup and restore owner | Additional coordination of service exposure and write access | Native interfaces cannot prevent an empty replacement accepting traffic. A new owner would need actual control over that effect. |

## Which to try first?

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
