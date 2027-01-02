# Backup CRD

A Backup requests one Restic snapshot of a filesystem PersistentVolumeClaim (PVC). After
[installing Backup](README.md#installation), select a cluster-wide
[BackupRepository](backup-repository.md) and a PVC.

```yaml
apiVersion: backup.chomage.dev/v1
kind: Backup
metadata:
  name: library-001
  namespace: backups
spec:
  repository: primary
  sourceNamespace: photos
  source: library-disk
```

This example creates the Backup in `backups` and reads `photos/library-disk`.
The Job, Pod and worker Secrets live in `photos`. Check the Backup status in
`backups`. Omit `sourceNamespace` when the PVC and Backup share a namespace.

## Spec

For an ordinary filesystem claim, supply `source`. Exactly one of `source` and `externalVolume` is required. The latter is for an external driver such as [Portable Storage](../portable-storage/README.md). Its `driver` identifies the executor and `handle` identifies the volume. The driver owns the transfer and status. Declaring an external volume alone starts no PVC worker.

The specification is immutable. Resource names can be up to 253 characters.

| Field | Type | Meaning |
| --- | --- | --- |
| `repository` | string | Required name of the cluster-wide BackupRepository. |
| `source` | string | Required PVC name for a filesystem backup. |
| `sourceNamespace` | string | Optional PVC namespace. Defaults to the Backup namespace. Requires `source`. |

## Source requirements

The controller reads the PVC and mounts it read-only. It requires a bound
filesystem claim with a volume name. An invalid source fails the request
before worker creation. No PV or PVC is modified.

| Reason | Action |
| --- | --- |
| `ClaimMissing` | Check the PVC name and namespace. |
| `ClaimNotBound` | Wait for binding. With delayed binding, start the workload first. |
| `ClaimUnavailable` | Check for deletion, a lost claim or block mode. |
| `SourceChanged` | Check whether the PVC was replaced or became unavailable during the Job. |
| `SourceApprovalConflict` | Check for a replacement Pod or a conflicting Job approval Secret. |

The Job records the PVC UID in a Kubernetes annotation. After scheduling,
the controller rechecks the claim and creates a Job-owned Secret containing
only the approved Pod UID. The Pod can briefly report
`CreateContainerConfigError` while waiting for this Secret.
A replacement Pod cannot reuse that approval. The controller checks the
source again during reconciliation and stops the Job on a mismatch.
The PVC UID never enters the Restic snapshot identity.

Create a new Backup after fixing the source. Keep the claim in place
until the Job finishes and `status.cleanup` reaches `Complete`.

Other writers can change files during a live backup. Pause writes or back up
a consistent application export when related files must agree.

## Verify the snapshot

For `Pending`, check `status.reason`. Verify repository readiness and volume binding.
See [operation results](README.md#read-the-result) for completion and cleanup.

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
`chomage-volume=photos/library-disk` as a tag. The namespace and PVC name
survive a rebuild when reapplied from Git. The `backup-<UID>` tag identifies
one request.

Restic uses the latest snapshot with the same host and source path as
the parent. It can skip reading file contents when the size, modification
time, change time and inode match. Each snapshot can still be restored
independently. This requires no extra volume or persistent cache.

Reusing a namespace and PVC name in the same repository continues the same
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
one positive rule, the worker adds `chomage-retained-complete` only after
a successful backup. Restic rewrites the snapshot when tagging it. The
worker publishes the new ID in `status.snapshot` and runs `restic forget`
only after verifying the ID change.
Rules combine by union. Counts use Restic calendar buckets. The within
window uses years, months, days and hours in order (for example 1m7d12h).
The current request tag is always kept. No prune runs.

**Deletion scope** covers every opted-in snapshot for this host and volume
tag in the repository, including earlier requests with different custom
tags, filters or retention settings. Use a consistent policy per volume.
Incomplete snapshots, manual requests without retention and older snapshots
with only `chomage-retained` are excluded from both counting and deletion.
Review those snapshots separately. If tagging fails or the new ID cannot
be verified, forget is skipped. Use the request tag to locate the snapshot
if the tagging report was lost.

Check `status.retention.phase`, `reason` and the optional `exitCode`.
A failed forget leaves `status.phase: Succeeded` and the snapshot ID intact.
An absent retention report gives no confirmation that cleanup ran.

## Backup field reference

`backup.chomage.dev/v1` · Namespaced scope · `backups`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `externalVolume` | object | Required when `source` is absent |
| `externalVolume.driver` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |
| `externalVolume.handle` | string | Required · min length `1` · max length `1024` |
| `repository` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |
| `source` | string | Required for PVC transfers · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |
| `sourceNamespace` | string | Optional with `source` · max length `63` · pattern `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` |
| `tags` | string[] | Optional · max items `32` · item pattern `^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,62}$` |
| `exclude` | string[] | Optional · max items `64` · item minLength `1` · item maxLength `256` |
| `excludeIfPresent` | string[] | Optional · max items `16` · item minLength `1` · item maxLength `128` |
| `excludeCaches` | boolean | Optional |
| `retention` | object | Optional · min keys `1` |
| `retention.last` | integer | Optional · min `1` · format `int32` |
| `retention.hourly` | integer | Optional · min `1` · format `int32` |
| `retention.daily` | integer | Optional · min `1` · format `int32` |
| `retention.weekly` | integer | Optional · min `1` · format `int32` |
| `retention.monthly` | integer | Optional · min `1` · format `int32` |
| `retention.yearly` | integer | Optional · min `1` · format `int32` |
| `retention.within` | string | Optional · min length `2` · pattern `^([1-9][0-9]{0,3}y)?([1-9][0-9]{0,3}m)?([1-9][0-9]{0,3}d)?([1-9][0-9]{0,3}h)?$` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `retention` | object | — |
| `retention.phase` | string | `Succeeded`, `Failed` |
| `retention.reason` | string | — |
| `retention.exitCode` | integer | — |
| `phase` | string | — |
| `reason` | string | — |
| `jobName` | string | — |
| `jobUID` | string | — |
| `podName` | string | — |
| `startedAt` | string | format `date-time` |
| `completedAt` | string | format `date-time` |
| `durationSeconds` | integer | format `int64` |
| `exitCode` | integer | — |
| `resticExitCode` | integer | — |
| `warnings` | string[] | — |
| `snapshot` | string | — |
| `bytesProcessed` | integer | format `int64` |
| `filesProcessed` | integer | format `int64` |
| `bytesAdded` | integer | format `int64` |
| `cleanup` | string | — |
