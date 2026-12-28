# Move one responsibility between agents

[Design](../../README.md) / [Infrastructure example](README.md) / [Distributions](distributions.md)

Move the management of `notes.example.test` from publisher A to publisher B.
The record should remain available throughout. Replacing a writer does
not require replacing the record.

```text
  Initial     A can write -------> record -------> B can observe
  Transition  A excluded           record          B can observe
  Intended    A excluded           record <------- B can write
```

These rows show allowed observations for a provider that can exclude a
writer without deleting data. A target with atomic reassignment can skip
the middle row. A short gap in repair authority can be acceptable even
when a gap in service would be unacceptable.

## How to recognize a safe transfer

1. Establish that the owner of the assignment has selected B for the
   exact effect. Verify that B observes the same target, source intent
   and ownership evidence. Where possible, test with read access first.
2. Prevent old writes from reaching the effect. Account for queued
   requests, previous sessions, cached credentials and alternate paths.
   Revoking a permission in a document is insufficient if the target
   still accepts A's writes.
3. Establish B's limited authority. B observes the current record before
   making any change. An already matching record stays untouched.
4. Verify a legitimate correction under B's authority. Reconnect A in
   a controlled test and verify it cannot overwrite B's result.

A provider-enforced change of accepted writer or a target that rejects
writes carrying an old assignment can establish exclusion. A timeout,
a missing heartbeat or one writer promising to stop cannot establish it
under a network partition.

[Try the four orders of one transfer](../../composition/interleavings.md#a-writer-overlaps-a-transfer).
Even a provider that rejects stale record versions can accept an old
writer after the assignment has changed.

## Resume in the middle

| Fresh observations | Response |
|---|---|
| A remains authorized, B can only observe | Continue under A until the assignment can safely change. |
| Neither can write, service still works | Preserve the record and restore the authorized writer from current evidence. |
| Both can write and the scope overlaps | Report the conflict. Prevent competing writes before repairing drift. |
| A returns with an old selection | The target rejects obsolete writes. A rereads its current assignment. |
| Access to the assignment source is lost | Do not promote a replacement based on silence. |

## If the provider cannot exclude A

For effects that tolerate concurrent identical operations, demonstrate
that the target actually enforces a single result even across revisions.
Two writers with different desired revisions are a harder case. If the
effect requires exclusivity and no means of exclusion exists, leave
automatic movement unsupported.

The obligation is specific to the effect. A second observer, a new UI or
an independent record in another zone can operate without transferring
this assignment.
