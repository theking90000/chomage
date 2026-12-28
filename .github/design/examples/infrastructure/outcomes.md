# What the team wants to achieve

[Design](../../README.md) / [Infrastructure example](README.md) / Operator goals

Follow one installation across its lifetime. A small team has two existing
machines, a private repository and an ordinary web application called
`notes`. Its chart accepts an existing database credential. It knows
nothing about Chomage. The team needs the service and its data to survive
the loss of the original computer.

## Start with what exists

The operator selects a trusted revision and identifies the intended
machines independently. An existing installation that already satisfies
the declaration requires no writes. Uncertain identity preserves the host.
An empty machine inventory on a fresh computer proves nothing about the
machines outside it.

**Acceptance.** Stop immediately after a boot change. A second execution
observes the actual host, distinguishes temporary media from the intended
installation or reports exactly which evidence it lacks. It cannot infer
permission to erase a disk from lost contact.

## Install an ordinary application from one accepted change

```text
  Author declares notes at an approved release
              |
              +---- software is available
              +---- workload can obtain its own credential
              +---- data survives replacement of the workload
              +---- clients can reach the expected endpoint
              |
              v
  A client can save a note and read it back
```

Each line names an independently testable condition. A component that
reports a successful chart installation can establish only part of this
outcome. Use a disposable test account or a read-only check where writes
would affect real users.

**Acceptance.** An authorized editor, automation and a human committing
the same admissible change obtain the same result. A missing provider
token blocks only the work that depends on it. Supplying the token through
an approved encrypted declaration lets that work resume automatically.

## Turn the original computer off

Move selected responsibilities to agents with their own access to the
required inputs and targets. Prove that the previous writers can no longer
compete for the same effects.

**Acceptance.** [Disconnect the computer](absence.md). Commit an ordinary release update,
restart the responsible agents and introduce drift in a managed field.
They apply the update and correct the drift without an interactive unlock.
They preserve unrelated fields.

## Change the installation

Add a machine, change a peer, rotate a credential, then withdraw a release.
Ask which owners can observe each change and what each must preserve.

**Acceptance.** Delay a peer observation and fail a credential rotation.
Unrelated applications still progress. Deleting a release leaves retained
data recoverable. A repeated pass on the same verified state is quiet.

## Lose the infrastructure

```text
  Trusted revision + independent access + surviving backups
                              |
                              v
       Re-establish the conditions needed by each owner
                              |
                              v
         Verify the service and the recovered data
```

**Acceptance.** Begin with no process state, previous API inventory or
working cluster. Recover access independently. Rebuild only what can be
identified and safely owned. Read a note saved before the loss and report
the [actual recovery point](restore.md). If an irreplaceable input is
missing, identify it before creating an empty replacement that could
hide the loss.

These are product tests. The same [feedback loop](agent.md) must explain
these outcomes.
