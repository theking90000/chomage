# Try different compositions

[Design](../README.md) / Examples

Choose the smallest arrangement that can survive the failure the operator
actually cares about. Each example introduces a choice. Deleting any one
example should leave the [reasoning about composition](../composition/README.md)
intact.

```text
  "Keep the team able to read its notes after a machine changes"

       One provider        Two independent tools       A larger composition
       with this promise   with compatible contracts   with several owners
             |                       |                          |
             +-----------------------+--------------------------+
                                     v
                     Test from the reader's point of view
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

A working solution to the first question can fail the larger requirement.
Keep the simpler arrangement available for the cases it does satisfy.
Neither where a participant runs nor how many components it contains
tells us which promise it can keep.

For a decision on the team's larger request, read
[the feasibility assessment](assessment.md) and
[a small comparison that could change it](trial.md).
