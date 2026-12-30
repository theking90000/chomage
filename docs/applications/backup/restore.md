# Restore CRD

A Restore recovers one Restic snapshot into an empty filesystem PVC.
[Install Backup](README.md#install) and create the destination claim in the Restore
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

All fields are required and immutable. None have defaults.

| Field | Type | Meaning |
| --- | --- | --- |
| `repository` | string | Name of the BackupRepository holding the snapshot, up to 253 characters. |
| `snapshot` | string | Full ID from a successful Backup or `restic snapshots --json`. Supply exactly 64 lowercase hexadecimal characters. |
| `destination` | string | Name of an existing empty filesystem PersistentVolumeClaim, up to 253 characters. |

The Job reserves the destination name within its namespace, even if the
PVC is deleted and recreated. Other Restores wait with `DestinationInUse`
until the worker is gone. After saving the result and removing the worker,
the controller reports `status.cleanup: Complete`.

Keep the original PVC until cleanup finishes. The controller records its UID
on the Job and fails the Restore with `DestinationChanged` if it observes
deletion or replacement. Kubernetes mounts PVCs by name, so a worker might
access a replacement before the controller detects it. Inspect the replacement
before using it.

Keep workloads off the destination until verification succeeds. The controller
checks for active Pods before starting the Job. This check cannot prevent
a new writer from starting later. The worker checks for an empty directory
and runs Restic with `--overwrite never --verify`.

## Verify recovery

```sh
kubectl -n photos get restores.backup.chomage.dev recover-library -o yaml
```

| Status | Action |
| --- | --- |
| `Pending` | Check repository readiness and claim availability. For `DestinationInUse`, wait for the other Restore to finish or stop other workloads using the claim. |
| `Running` | [Follow progress](README.md#follow-progress) while Restic restores and verifies files. |
| `Succeeded` | Confirm `status.snapshot`, `filesProcessed` and `bytesProcessed` before attaching the workload. |
| `Failed` | Inspect `status.reason`, `warnings` and the [Job details](README.md#read-the-result). Even a `lost+found` directory triggers `DestinationNotEmpty`. |

Deleting a Restore can interrupt its Job. Failed or interrupted restores can
leave partial files on the claim. Inspect those files and use a new request
with a fresh empty claim for a retry.

[API definition](../../../applications/backup/chart/crds/restores.yaml)
