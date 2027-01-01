# Restore CRD

A Restore recovers one Restic snapshot into an empty filesystem PVC.
[Install Backup](README.md#installation) and create the destination claim in the Restore
namespace. Select a cluster-wide [BackupRepository](backup-repository.md).
The original [Backup](backup.md) resource can be absent.

```yaml
apiVersion: backup.chomage.dev/v1
kind: Restore
metadata:
  name: recover-library
  namespace: photos
spec:
  repository: primary
  snapshot: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
  destination: recovered-library
```

## Spec

For an ordinary filesystem claim, supply `destination`. Exactly one of `destination` and `externalVolume` is required. The latter is for an external driver such as [Portable Storage](../portable-storage/README.md). Its `driver` identifies the executor and `handle` identifies the volume. The driver owns the transfer and status. Declaring an external volume alone starts no PVC worker.

For a PVC restore the three fields below are required. The specification is immutable.

| Field | Type | Meaning |
| --- | --- | --- |
| `repository` | string | Name of the BackupRepository holding the snapshot, up to 253 characters. |
| `snapshot` | string | Full ID from a successful Backup or `restic snapshots --json`. Supply exactly 64 lowercase hexadecimal characters. |
| `destination` | string | Name of an existing empty filesystem PersistentVolumeClaim, up to 253 characters. |

The Job reserves the destination name within its namespace, even if the
PVC is deleted and recreated. Other Restores wait with `DestinationInUse`
until the worker is gone. After saving the result and removing the worker,
the controller reports `status.cleanup: Complete`.

Keep the destination PVC until cleanup finishes. The controller records its UID
on the Job and fails the Restore with `DestinationChanged` if it observes
deletion or replacement. Kubernetes mounts PVCs by name, so a worker might
access a replacement before the controller detects it. Inspect the replacement
before using it.

Keep workloads off the destination until verification succeeds. The controller
checks for active Pods before starting the Job. This check cannot prevent
a new writer from starting later. The worker checks for an empty directory
and runs Restic with `--overwrite never --verify`.

## Verify recovery

| Status | Action |
| --- | --- |
| `Pending` | Check repository readiness and claim availability. For `DestinationInUse`, wait for the other Restore to finish or stop other workloads using the claim. |
| `Running` | [Follow progress](README.md#read-the-result) while Restic restores and verifies files. |
| `Succeeded` | Confirm `status.snapshot`, `filesProcessed` and `bytesProcessed` before attaching the workload. |
| `Failed` | Inspect `status.reason`, `warnings` and the [Job details](README.md#read-the-result). Even a `lost+found` directory triggers `DestinationNotEmpty`. |

Deleting a Restore can interrupt its Job. Failed or interrupted restores can
leave partial files on the claim. Inspect those files and use a new request
with a fresh empty claim for a retry.

[API definition](../../../applications/backup/chart/crds/restores.yaml)

## Restore field reference

`backup.chomage.dev/v1` · Namespaced scope · `restores`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `externalVolume` | object | Required when `destination` is absent |
| `externalVolume.driver` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |
| `externalVolume.handle` | string | Required · min length `1` · max length `1024` |
| `repository` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |
| `snapshot` | string | Required · pattern `^[a-f0-9]{64}$` |
| `destination` | string | Required for PVC transfers · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `phase` | string | — |
| `reason` | string | — |
| `jobName` | string | — |
| `jobUID` | string | — |
| `cleanup` | string | — |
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
