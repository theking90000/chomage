# Backup CRD

A Backup requests one Restic snapshot of a filesystem PersistentVolume (PV). After
[installing Backup](README.md#install), create the request in the same
namespace as the claim. Select a cluster-wide [BackupRepository](backup-repository.md).

```yaml
apiVersion: backup.chomage.dev/v1
kind: Backup
metadata:
  name: library-001
  namespace: photos
spec:
  repository: primary
  source: library-disk
```

## Spec

The specification is immutable. Resource names can be up to 253 characters.

| Field | Type | Meaning |
| --- | --- | --- |
| `repository` | string | Required name of the cluster-wide BackupRepository. |
| `source` | string | Required name of the cluster-scoped filesystem PersistentVolume (PV). For a bound PV, create the Backup in the namespace of its claim. |
| `onUnclaimed` | string | Optional. Defaults to `Fail`. Set `CreatePVC` to allow a temporary claim. |

## Back up an unclaimed PV

Use this form when a volume can be unclaimed at backup time. A Pod stopping
normally leaves the PVC bound. In that case Backup mounts the existing claim
read-only and leaves it intact.

```yaml
apiVersion: backup.chomage.dev/v1
kind: Backup
metadata:
  name: library-002
  namespace: photos
spec:
  repository: primary
  source: library-disk
  onUnclaimed: CreatePVC
```

By default an available, unclaimed PV produces `Failed` with
`reason: UnclaimedPV`. With `CreatePVC`, the controller creates a temporary
PVC named `backup-<Backup UID>` in the request namespace. It pins the
claim to the selected PV and waits for binding before starting the Job.
The PV must be available, unreserved and use the `Retain` reclaim policy.
Deleting a claim on a `Delete` volume can destroy its backing storage.
Backup refuses that operation with `UnsafeReclaimPolicy`.

After success or failure, the controller deletes its temporary PVC and
waits for Kubernetes to release the PV. It clears only the binding that
matches the recorded PV and temporary PVC identities. This lets Kubernetes
make the volume available for later claims. A finalizer also requests
cleanup if the Backup is deleted. Check `status.cleanup` for `Complete`
before starting another run. If cleanup stalls, check the reclaim policy,
PVC protection and PV phase. A PV already in `Released` state from an
unrelated claim requires operator recovery.

Other writers can change files during a live backup. Pause writes or back up
a consistent application export when related files must agree.

## Verify the snapshot

```sh
kubectl -n photos get backups.backup.chomage.dev library-001 -o yaml
```

For `Pending`, check `status.reason`. Verify repository readiness and volume binding.
For `PVNotFound`, check the PV name with `kubectl get pv`. For
`ClaimNamespaceMismatch`, create a Backup in the bound claim’s namespace. While `Running`, [follow the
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
