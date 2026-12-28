# Try different compositions

[Design](../README.md) / Examples

Choose the smallest arrangement that can survive the failure the operator
actually cares about. Each example introduces a choice. Deleting any one
example should leave the [reasoning about composition](../composition/README.md)
intact.

```text
  "Keep the team able to read its notes after a machine changes"

        Existing service ------------+
        Placement and proxy ---------+
        Two hosts with distinct jobs +----> Read the original note
        Team-managed installation ---+
               |
               +-- try two designs with the same additional requirements
```

- [Use the system already there](existing-service.md). Try solving the
  problem without deploying any software maintained by Chomage.
- [Connect two ordinary tools](direct.md). Change one observation and
  see what extra behavior appears without a shared control service.
- [Give two existing machines different jobs](hosts/README.md). Disconnect
  the original computer. Change how release decisions arrive without
  changing how the application runs.
- [Give two arrangements the same infrastructure test](team.md).
  The team also wants to supply its own machines, approve changes in
  a private repository and recover the installation independently.
  Try [existing tools alone](native/README.md) alongside
  [additional shared contracts](infrastructure/README.md).

The first examples vary what the operator agrees to supply. They
illustrate different choices. Only the last comparison holds the team's
full requirements fixed. A working answer for the reader can still fail
the team's requirements for delegation or recovery.

For a decision on the team's larger request, read
[the feasibility assessment](assessment.md),
[what the exercises establish](findings.md) and
[what remains unproven](unresolved.md). Try
[a small comparison](trial.md).

Then test two different losses. [Restore an older database](after-loss.md)
while the rest of the world keeps changing. Or
[remove Chomage from a working installation](exit.md) while keeping
the service, its data and the ability to maintain it.
