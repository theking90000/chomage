# Backup CRD

A Backup requests one Restic snapshot of a filesystem PVC. After
[installing Backup](README.md#install), create the request in the same
namespace as the claim and the [BackupRepository](backup-repository.md).

```yaml
apiVersion: backup.chomage.dev/v1
kind: Backup
metadata:
  name: library-001
  namespace: photos
spec:
  repository: primary
  source: library
```

## Spec

Both fields are required, immutable names of up to 253 characters.
Neither has a default.

| Field | Type | Meaning |
| --- | --- | --- |
| `repository` | string | Name of the BackupRepository that will hold the snapshot. |
| `source` | string | Name of the existing filesystem PersistentVolumeClaim to mount read-only. |

Other writers can change files during a live backup. Pause writes or back up
a consistent application export when related files must agree.

## Verify the snapshot

```sh
kubectl -n photos get backups.backup.chomage.dev library-001 -o yaml
```

For `Pending`, check `status.reason`. Verify the repository is ready, the
claim exists and Kubernetes can mount it. While `Running`, [follow the
Job logs](README.md#follow-progress).

Use the full `status.snapshot` ID for a [Restore](restore.md) only after
`status.phase` reaches `Succeeded`. Restic exit code 3 produces
`Failed` with reason `IncompleteSnapshot`, even when an ID is present.
Check `status.warnings` and the [Job details](README.md#read-the-result).

| Status field | Meaning |
| --- | --- |
| `durationSeconds` | Seconds from Job start to completion, including startup time. |
| `filesProcessed` | Number of files Restic processed. |
| `bytesProcessed` | Logical size of the data processed. |
| `bytesAdded` | Packed bytes added to the repository after deduplication. |

Create a new request for another snapshot or a retry. Deleting a Backup
can interrupt its Job and removes its status. It preserves remote snapshots.
Use `restic snapshots --json` to find snapshots tagged with
`backup-<Backup UID>` if the original status is unavailable.

[API definition](../../../applications/backup/chart/crds/backups.yaml)
