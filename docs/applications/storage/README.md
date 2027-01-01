# Storage

Use [LocalStorageClass](local-storage-class.md) to offer storage on one
machine to applications through Kubernetes PersistentVolumeClaims (PVCs).
Kubernetes schedules each workload on the machine that holds its data.

## Choose a storage class

| | LocalStorage | PortableStorage ([proposed](https://github.com/theking90000/chomage/pull/165)) | [RemoteStorage](../remote-storage/README.md) |
| --- | --- | --- | --- |
| Data location | One machine | Local disk with Restic recovery | Remote provider |
| Backing resource | `StoragePool` | `StoragePool` | `RcloneRemote` |
| Class declaration | `LocalStorageClass` | `PortableStorageClass` | `RemoteStorageClass` |
| Application request | PVC | PVC | PVC |
| Provisioning | Chomage local PV | Chomage CSI | Veloxpack rclone CSI |
| Access | ReadWriteOnce | ReadWriteOnce | ReadWriteMany with delayed visibility |
| Moving between nodes | Data stays on its node | Recover on another node | Mount the same remote path |
| Network needed for data | Local I/O | Backup and recovery | Remote I/O |
| Reclaim policy | Retain | Retain | Retain |

For a media server, keep the catalog database on local or portable storage.
Use remote storage for the media files if readers can tolerate a delay.

## Install

Update the Chomage operator first. It must support the
[StoragePool consumer finalizer](../../resources/storage.chomage.dev/storage-pool.md#remove-a-pool)
so Talos keeps a pool mounted while a volume uses it. Keep the operator
and Storage running until all retained volumes and workers have been removed.

In your infrastructure checkout, run `chomage add storage`. Choose a chart
repository and tag. Review and confirm the local commit. The CLI writes a
[Package](../../resources/packages.chomage.dev/package.md) like this one.
Keep the actual digest resolved by the CLI.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: storage
spec:
  repositoryRef:
    name: official
  chart: storage
  digest: sha256:1111111111111111111111111111111111111111111111111111111111111111
```

Run `chomage doctor`, review the commit and push it to the branch followed
by Flux. Wait for the controller and CRD before publishing allocations.

```sh
kubectl -n chomage-system rollout status deployment/storage
kubectl get storagepools
```

The chart creates a dedicated `chomage-storage` namespace with the
`privileged` Pod Security level to allow hostPath mounts. Restrict write
access to this namespace to trusted operators. Each preparation Job runs
as UID 0 with all capabilities dropped, no API token and only the selected
pool mounted. The controller stays in `chomage-system`. Restrict
PVC creation and updates to trusted users who can access all pool data.

## Allocate storage

1. If needed, run `chomage storage pool add` to declare a writable
   [StoragePool](../../resources/storage.chomage.dev/storage-pool.md).
   Choose `system` for space on the machine or `existing` for a data partition.
2. Run `chomage storage class add`. Select the pool, name the class and
   optionally choose a base directory for generated volumes.
3. Review the local commit, run `chomage doctor` and push. Check
   `kubectl get localstorageclasses` and `kubectl get storageclasses`.

See the [claim examples](local-storage-class.md#request-a-new-directory)
to create a directory or expose existing files. Configure independent
[backups](../backup/backup.md) for anything you need to recover.
