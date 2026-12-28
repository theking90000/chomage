# Remove participants from the same installation

[Design](../../README.md) / [Infrastructure example](README.md) / [One arrangement](arrangement.md)

Keep the [interactions](arrangement-edges.md) fixed. Remove different
participants and look for the first obligation that can no longer be met.
These are independent exercises. Restore the original conditions between
them.

```text
       original computer        beacon             atlas
             |                    |                  |
       capacity changes       target API     service and database

       independent of all three
       approved source, account access, artifacts, backup and recovery keys
```

## Remove the original computer

Submit `r41` and verify [one saved note](notes.md). Restart the publisher,
expire its session and submit `r42`. Check actual adoption and renewal.
Preserve the application if the new version is invalid.

Corrections to physical installations can wait for an authorized owner
under this team's choice. A hidden dependency on that computer for a
routine release fails the test.

## Remove beacon

The service on `atlas` might keep answering. The assumed control plane
has disappeared. A working endpoint cannot prove that new declarations,
scheduling or drift repair still work. Establish which members and
assignments survive before attempting replacement.

If the team requires uninterrupted control during this loss, reject this
placement. Its independent workers cannot supply the missing control plane.
If adding replacement capacity, test [who else counts on the same spare](../../composition/reserve.md).

## Remove atlas

The API may still be reachable. Its requests say nothing about the
survival of `team-notes`. A replacement must recover the dataset before
its new instance accepts writes. Hosting backups only on the failed
machine would violate the declared failure boundary.

## Remove all three

The independently preserved inputs are now the entire starting
environment. Rebuild on verified substitutes with the same authority
checks. Treat any reappearing old writer as a possible competitor until
excluded. Restore the [known point](restore.md). Verify what
[changed after that point](../after-loss.md) before serving.

## Remove the supposed independent source instead

Keep all three machines. The service may run and the target may repair
retained requests within their validity. Can the team still identify its
accepted configuration on replacement equipment? Having access to a
repository account cannot restore a repository whose only copy was lost.

Whether to preserve an independent copy of the selected history and
artifacts depends on which losses the team wants to survive. Name that
choice explicitly.

Try [hosting the Git service on these same machines](self-hosting.md).
That changes which copy of history the team can rely on after a loss.
