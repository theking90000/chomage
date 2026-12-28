# How much power should an application writer have?

[Design](../../README.md) / [Infrastructure example](README.md) / [Authoring](authoring.md)

The team wants both engineers and automation to install `notes` while
the original computer is off. It also wants to keep control of provider
accounts and recovery material. Compare two agreements with the same
software and the same hosting arrangements.

## Entrust a team with its application

```text
     Team chooses software and settings
                       |
                       v
        isolated application destination
          |                           |
     team database             team's own secrets
```

Assume a real boundary confines what the destination and its workloads
can reach. The team accepts responsibility for the software it runs
and for the data and credentials deliberately placed inside. Its members
can install ordinary applications within that scope without a central
per-release approval.

Test a release requesting a different team's dataset, unrestricted DNS
writer access or control over the boundary itself. A separate owner must
prevent the extra effect. If a namespace alone cannot provide the
required isolation, the team needs a stronger arrangement or a narrower
promise.

## Delegate only a particular choice

```text
     Team approves software and limits -----+
                                            v
     Bot chooses an eligible version ---> protected selection
                                            |
                                        deployment
```

The bot is allowed to select an eligible update. It cannot change the
approved origin, choose arbitrary code, alter credential bindings or
assign a more powerful workload identity. Enforce that distinction on
the actual selection and the resulting workload. A check on the version
string alone cannot exclude a changed dependency.

## Compare the same proposed edits

| Proposal | Team in the first agreement | Bot in the second |
|---|---|---|
| Select an eligible patch | Within scope | Within scope |
| Choose new code that can use the team's own database | Within the power the team accepted | Requires a new independent decision |
| Read a neighboring application's secret | Outside scope | Outside scope |
| Give the release owner control over its own limits | Outside scope | Outside scope |

The editor, dashboard and direct Git routes should agree for the **same
actor and effective change**. Different actors can legitimately receive
different answers through the same editor.

For a first installation, prefer the simpler team agreement only where
the team can actually accept the full [indirect reach](indirect-access.md)
of its choices. Use the narrower path for a helper that should propose
routine changes without acquiring those powers. Neither agreement gives
an application the independent material needed to rebuild everything.
