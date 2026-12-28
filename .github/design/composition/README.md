# Build a whole from independent behavior

[Design](../README.md) / Composition

Imagine a reader who always uses the same name to reach a service. The
machine serving it can disappear. The reader wants the same service to
be reachable again without learning a new address.

What would have to remain true? First ask someone outside the system to
demonstrate the result.

```text
  Before a move       reader -- same name --> intended service on A
  After a move        reader -- same name --> intended service on B
```

The reader can check the identity and content of the answer. They care
about the interruption they experienced. They have no reason to specify
how many processes maintain the behavior.

## Find a composition

One existing system keeps the service running somewhere and exposes its
current address. Another maintains the association between a name and a
chosen address. Neither promise alone satisfies the reader.

```text
  Before connecting the systems

  Placement needs capacity             Naming needs a destination
      |                                     |
      v                                     v
  Serving location                     Resolvable name

  Connect the matching conditions

             +-----------------------------------------------+
  Capacity ->| Placement ---- current location ----> Naming  |-> Stable name
             +-----------------------------------------------+
                                    |
                       Who can see a stale location?
```

The composition supplies one of its own prerequisites internally.
Naming no longer needs a person to enter a destination on every move.
The operator still owes capacity, an accepted service selection and the
means to maintain the name. The reader still needs to reach the result.

## Check the connection

Placement might expose the assigned address before the service is ready.
Naming might need an address that already serves the correct content.
Similar field names hid a gap. Publishing faster would make it worse.

A solution might already exist. Placement may expose a verified serving
endpoint which Naming can use directly. Another arrangement might keep
a stable front door and change its backend. Both can satisfy the reader.
If a single managed service already does so under the required conditions,
try removing both proposed parts.

## Look inside, then zoom out

Placement may itself compose a scheduler, a process supervisor and a
readiness check. Naming may be an independent service. Each can change
internally as long as its observable behavior still satisfies the other.
A third system can now rely on the whole to send a request by name.

## Try it yourself

First, [try removing every agent](necessity.md). A small change in the
reader's requirement can justify a new interaction or make it impossible.

Follow [two systems becoming one](inside.md) through two levels of
composition. See [why the catalog settles](convergence.md) even when its
participants act in different orders. [Move a decision across the
boundary](cuts.md) and see what breaks [while a reader still holds an
old answer](readers.md). Ask [what the whole can honestly report](evidence.md).

Ask [what the outside must still supply](environment.md). Remove
the editor's computer, then the serving site. See [what it would
take to start again](start.md).

[Regroup the participants](regroup.md) without changing their interactions.
[Trace what crosses a boundary](boundary.md), [check a substitution](substitution.md)
and [estimate the maintenance cost](maintenance.md).
Then [change the order of events](interleavings.md),
[overlap two editions](editions.md) or
[let two corrections interact](feedback.md). Each can reveal a
[counterexample](counterexamples.md) even when each participant keeps
its own promise. [Put a limit on capacity](capacity.md) and see why
one loop recovers quickly but keeps making unnecessary changes.
