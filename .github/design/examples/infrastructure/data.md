# What must survive?

[Design](../../README.md) / [Infrastructure example](README.md) / Data and recovery

Start a replacement environment with an empty API and no usable copy of
the original process state. Which obligations can it reconstruct, and
which facts or bytes would be lost?

```text
  Trusted revision --------> Desired installation
  Recovery material -------> Access to existing systems
  Ownership evidence ------> Safe adoption and withdrawal
  Consistent backup -------> User data at a known point
  Fresh observations ------> What is true now
```

These inputs have different owners, durability requirements and failure
domains. Some can share a physical store if the necessary independence
still holds.

| What the operator needs | Preserve independently | Reconstruct by observation |
|---|---|---|
| The selected software | Accepted intent and access to the exact artifacts | Running versions and drift |
| Control of infrastructure | Trust anchors, recoverable credentials and target bindings | Provider accounts, live endpoints and attached disks |
| Authority to continue | Current policy and any necessary history of spent decisions | Whether a specific effect is still justified |
| A user's notes | Application-consistent content and its restoration dependencies | Availability and freshness of the restored service |
| Progress after interruption | Durable external operation identities where consequences require them | Actual outcomes, never inferred from a missing process |

A private repository can contain all desired declarations and sealed
recovery material without containing every independent authority record,
software artifact or user database. State exactly what a replacement can
recover from the repository alone. [Remove every other source](repository-boundary.md)
to test the limit.

## A practical loss test

The team chooses to tolerate the loss of the original computer and all
machines running `notes`. Its Git copy, independent recovery material
and a backup store survive. If provider authentication or a backup key
lives only inside the failed machines, the promised recovery does not
hold. If the backup and live volume share the failed storage system,
two logical copies do not satisfy this failure model.

Run the same reasoning for accidental deletion and hostile modification.
An actor able to erase both live data and every recovery point defines
a different risk from a broken disk.

## Follow one dataset

- [Storage](storage.md) establishes which data an application uses.
- [Backup](backup.md) maintains usable recovery points.
- [Restore](restore.md) verifies a recovered copy without endangering the original.
- [Rebuild](rebuild.md) reconnects observations across independent owners.
- [Retirement](retirement.md) separates cleanup from destruction.

The choice of backup engine, storage provider and host is deliberately
open. For each one, demonstrate the required outcome with its native
capabilities before adding another writer.
