# Rebuild with no privileged recovery role

[Design](../../README.md) / [Infrastructure example](README.md) / [Data and recovery](data.md)

Disconnect the operator's original computer and all machines in the
installation. Start with independently preserved material on equipment
the operator can authenticate. Any arrangement able to supply the
necessary conditions can perform this exercise.

```text
    Trusted history -----> accepted selection ----> software and declarations
    Independent access --> verify new targets ---> capacity and accounts
    Backup access -------> isolated restore -----> verified dataset
    Current assignments -> exclude old writers --> safe replacement
                                                        |
                  service identity + data + access -----+
                                   |
                             client checks
```

Each line can be investigated independently. Work at the right depends
on particular observations to its left. No participant interprets this
drawing as a sequence to execute.

## Start with an empty inventory

Discover which provider records, assignments, disks and external accounts
still exist. Reestablish the source's authenticity and current selection.
A trusted historical checkout can describe what was desired yesterday.
It cannot prove permission to undo later revocations.

Use [machine identity](first-contact.md) and [cluster lineage](cluster.md)
to distinguish a new target from a rediscovered installation. Rebuild
the selected capacity under the same rules as any other assignment.
An old disk confirmation cannot be reused for a new target.

## Work that can proceed while data is missing

The release owner can identify the selected artifacts. The credential
owner can verify the replacement's permitted recipients. The data owner
can locate [usable points](backup.md). None can conclude that an empty
database is the requested result.

After an [isolated restore](restore.md), the application must use the
chosen copy. Verify it by reading a known note through the intended name.
Record the effective recovery point, observed interruption, unresolved
loss and dependencies that still rely on a human. Test a new accepted
change with that human disconnected.

## What if an old machine returns?

An unreachable system may still be writing to a provider. Exclude its
obsolete assignment at the real effect. Compare independent histories
before selecting one dataset for continued use. Do not silently merge or
discard divergent writes.

If a provider cannot distinguish the old writer from the replacement,
safe [handover](handover.md) remains unresolved. A successful restoration
of bytes does not settle that question. Keep independent read-only work
available where the data owner permits it.
