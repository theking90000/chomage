# Storage

Use [LocalStorageClass](local-storage-class.md) to offer storage on one
machine to applications through Kubernetes PersistentVolumeClaims (PVCs).
Kubernetes schedules each workload on the machine that holds its data.

## Choose a storage class

| | LocalStorage | [PortableStorage](../portable-storage/README.md) | [RemoteStorage](../remote-storage/README.md) |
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

## Installation

```sh
chomage add storage
```

Use the [official repository and chart digest](../README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: storage
spec:
  repositoryRef: {name: official}
  chart: storage
  digest: "sha256:<64 hexadecimal characters>"
```

Use an operator that keeps pools mounted while volumes are in use. Restrict access to the privileged `chomage-storage` namespace and creation of claims to users trusted with the pool's contents.

## Allocate storage

1. If needed, run `chomage storage pool add` to declare a writable
   [StoragePool](../../resources/storage.chomage.dev/storage-pool.md).
   Choose `system` for space on the machine or `existing` for a data partition.
2. Run `chomage storage class add`. Select the pool, name the class and
   optionally choose a base directory for generated volumes.

See the [claim examples](local-storage-class.md#request-a-new-directory)
to create a directory or expose existing files. Configure independent
[backups](../backup/backup.md) for anything you need to recover.
