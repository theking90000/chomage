# Same team, same loss, different compositions

[Design](../README.md) / [Examples](README.md)

A team wants to run an ordinary application on its own equipment.
Compare two arrangements against the same requirements. An easier
installation or a smaller codebase counts only if it still meets the
team's needs.

The machines, application and records in this exercise are synthetic.
`notes` stands for an unmodified application with the stated interfaces.
For a real trial, choose an upstream chart and verify those assumptions
before crediting either arrangement with a working installation.

## What the team supplies

A computer, two identified machines called `beacon` and `atlas`, a private
repository, independently held access to the relevant accounts and a
place to keep backups outside those machines. The team controls a DNS
zone. It accepts a temporary service interruption after a machine loss.
It wants to choose which disks may be repurposed.

For this comparison the repository contains all desired declarations.
The team accepts native formats and several independent tools. It has
chosen an unmodified chart for `notes`. It wants an ordinary authorized
change to be sufficient once it has delegated the necessary work.

```text
     Existing equipment + trusted choices + independent access
                        |
              +---------+---------+
              v                   v
     Existing tools only   Try additional contracts
              |                   |
              +---------+---------+
                        v
       Same checks by the same team from outside
```

## Use identical inputs

The team wants to connect an existing database to the service. Include
the cost of establishing and protecting that database in both trials.
For a separate trial, [start without an existing binding](infrastructure/profiles.md).

Before deploying the chart, put a synthetic note `N-1000` in the
intended dataset. Keep its expected content independently. The first
client must read it. Saving and reading a new note alone could also
succeed against a freshly initialized, wrong database.

| Choice in this exercise | Value |
|---|---|
| Approved source selection | `r41` installs the unmodified `notes` chart at `1.4.0` in namespace `notes` |
| Next selection | `r42` requests `1.4.1` with the same data and access requirements |
| Public service | `notes.example.test` |
| Dataset and approved credential | `team-notes` and `notes-db-3`, supplied as entry `password` of Secret `notes-db` |
| Dashboard exercise | One existing provider token for a separate DNS workload |
| Recovery objective | At most six hours of lost changes, with independently usable backups |

Use synthetic records. Commit `N-1042` at 10:17 UTC. Take a consistent
point at 10:30. Commit `N-1080` at 12:45. Simulate loss at 14:00 without
deleting any of the test records. A restore from 10:30 has to include
`N-1000` and `N-1042`. It offers no promise about `N-1080`.

Now [leave the rest of the world running](after-loss.md). Keep a later
revocation and a completed report outside the backup.

## What counts as a pass?

| Intervention | Evidence to ask for |
|---|---|
| Start with the machines and the computer | The intended hosts serve the intended system. Repeating the work preserves an existing match. No disk is erased by implication. |
| Disconnect the computer | An accepted change installs `notes`. A client saves and reads a note at `notes.example.test`. Managed drift is repaired. |
| Introduce a required provider token from a dashboard | A trusted editor can seal the token once. The delegated owner adopts it. A writer of sealed declarations alone cannot redirect the credential. |
| Change an application outside its ordinary permissions | The extra effect is withheld. Another ordinary change still makes progress. |
| Stop the active writer during a change | The replacement can distinguish a finished effect from one still missing. A delayed old write cannot reverse the new selection. |
| Lose the computer and both machines | Rebuild on substitutes. Read a note at the agreed recovery point. Account for anything newer that may have been lost. |
| Withdraw the application | Verify the endpoint closes. Retain the data under its own policy. |

The editor test assumes a trusted place for plaintext entry. Change that
assumption and the team has to evaluate a different credential path.

## Competing proposals

Read [the feasibility assessment](assessment.md) for the shortest
route through the trade-offs.

Try [existing tools alone](native/README.md) and
[an arrangement with additional shared contracts](infrastructure/README.md).
Both proposals leave open questions. An untried tool, a missing guarantee
or an untested recovery procedure remains an open result in either one.

[One concrete placement](infrastructure/arrangement.md) makes the second
proposal specific enough to test against the loss of each machine.

The [comparison](native/comparison.md) identifies which differences could
actually change the outcome. The infrastructure installation is one use of
the [composition argument](../composition/README.md). Another team can
choose different goals without changing the argument.
