# When one agent runs another

[Design](../../README.md) / [Infrastructure example](README.md) / [Distributions](distributions.md)

A parent can maintain the conditions in which another agent operates.
It can use an existing workload controller, supervise a process or call a
composition in the same process. The child's domain contract stays the
same.

```text
  Parent's desired condition                Child's desired condition
  "The assigned worker can run"            "The requested record exists"
               |                                          |
       observe instance                          observe provider
               |                                          |
  correct placement and access                 correct owned records
```

An agent running successfully says little about its domain result. The
parent can verify placement, identity and access. The child can verify
the external effect. Both can explain unmet conditions independently.

## Choose a boundary for a reason

| Arrangement | Useful when | What to verify |
|---|---|---|
| Inside the same process | Code and accessible credentials share a trust boundary | No hidden dependency on a previous call or a global environment |
| An independently supervised process | A separate lifetime or failure domain matters | Effective isolation, cancellation, input replacement and orphan handling |
| A native workload | A target already maintains placement and restart | Actual workload identity, current revision, access and service behavior |

Process separation alone cannot establish trust. Check who can replace
the program, inspect it or exercise the same powers.

## Interruption changes the observation

If the parent restarts while the child remains active, first establish
which child already owns the work. If the parent loses track of it, use
the same [handover](handover.md) rules as for another host. A fresh process
must not automatically become a competing writer.

If the child restarts after changing the world, compare again. A parent
can make the child available for another pass. It cannot infer whether a
particular external write succeeded from an exit code.

## Withdrawal has two scopes

Ending a worker's execution and withdrawing the effects it managed are two
decisions. A parent can stop a worker for maintenance while its managed
record remains desired. A withdrawal that needs the worker to remove
owned effects must preserve enough access and lifetime for that cleanup.

The same applies when the child is a composition. The parent should not
need the internal execution history of every descendant.
