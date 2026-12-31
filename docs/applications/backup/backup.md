# Backup CRD

A Backup requests one Restic snapshot of a filesystem PersistentVolume (PV). After
[installing Backup](README.md#install), select a cluster-wide
[BackupRepository](backup-repository.md) and a PV.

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

## How Backup selects a claim

The same declaration works for both bound and available PVs. Kubernetes
mounts the selected claim read-only in the backup Job.

| PV state | Behavior |
| --- | --- |
| Bound | Reuse the existing PVC in the Backup namespace. Leave it intact regardless of the reclaim policy. |
| Available, unreserved and `Retain` | Create `backup-<Backup UID>` in the Backup namespace, pin it to the PV and wait for binding. |
| Available with another reclaim policy | Fail with `UnsafeReclaimPolicy`. Deleting a temporary claim could destroy the data. |
| Reserved, released or otherwise unavailable | Fail without taking over the volume. Check `status.reason`. |

Stopping an application Pod normally leaves its PVC bound. Backup can reuse
that claim even when no Pod has it mounted.

After success or failure, the controller saves the result, deletes the worker
Job and waits for its Pods to disappear. It then deletes its temporary PVC and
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

## Snapshot identity

The example stores `photos/library-disk` as the Restic host and
`chomage-volume=photos/library-disk` as a tag. The namespace and PV name
survive a rebuild when reapplied from Git. The `backup-<UID>` tag identifies
one request. Kubernetes UIDs still protect live volume operations.

Reusing a namespace and PV name in the same repository continues the same
history, even across clusters. Use separate repositories for unrelated data
with identical names. Existing snapshots keep their original metadata.

## Optional filters, tags and retention

Apply the updated Backup CRD and upgrade the controller and worker before
creating requests with these fields. Older schemas may silently drop options.

```yaml
apiVersion: backup.chomage.dev/v1
kind: Backup
metadata:
  name: library-nightly-001
  namespace: photos
spec:
  repository: primary
  source: library-disk
  tags: [nightly]
  exclude: ["*.tmp"]
  excludeIfPresent: [".skip-backup"]
  excludeCaches: true
  retention:
    last: 3
    hourly: 24
    daily: 7
    weekly: 4
    monthly: 12
    yearly: 3
    within: 48h
```

All additional fields are optional. Each exclude pattern or marker becomes
one Restic argument. Cache exclusion uses CACHEDIR.TAG. Test filters before
enabling retention. Custom tags reserve the prefixes `backup-` and `chomage-`.

Omit retention to keep a snapshot outside automatic cleanup. With at least
one positive rule, the worker tags the snapshot `chomage-retained` and runs
`restic forget` only after a successful backup with a full snapshot ID.
Rules combine by union. Counts use Restic calendar buckets. The within
window uses years, months, days and hours in order (for example 1m7d12h).
The current request tag is always kept. No prune runs.

**Deletion scope** covers every opted-in snapshot for this host and volume
tag in the repository, including earlier requests with different custom
tags, filters or retention settings. Use a consistent policy per volume.
Incomplete snapshots may also carry these tags. A failed backup never
triggers forget. Manual requests without retention and legacy snapshots
are excluded.

Check `status.retention.phase`, `reason` and the optional `exitCode`.
A failed forget leaves `status.phase: Succeeded` and the snapshot ID intact.
An absent retention report gives no confirmation that cleanup ran.
