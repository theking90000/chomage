# Storage pools

A [StoragePool](resources/storage.chomage.dev/storage-pool.md) makes space on one machine available to the cluster. A storage class describes how applications can request that space. A persistent volume claim (PVC) is a workload's request for storage.

## Choose a disk

Run `chomage storage pool add` or declare a pool in Git. The [operator](distributions.md#inside-kubernetes) manages its mount.

```yaml
apiVersion: storage.chomage.dev/v1
kind: StoragePool
metadata:
  name: node01-data
spec:
  machine: node01
  system: {}
```

This pool shares the system disk with logs, images and other system pools. A full disk can interrupt the machine. Reinstalling Talos can erase this data.

For a separate disk, select an [existing partition](resources/storage.chomage.dev/storage-pool.md#use-an-existing-partition) by its partition UUID. Use read-only mode to inspect existing data. The choice of disk is permanent for the lifetime of the pool.

## Choose how the workload uses storage

- [Storage](applications/storage/README.md) keeps files on a single machine. The workload follows its data.
- [Portable Storage](applications/portable-storage/README.md) can recover a volume on another eligible machine from a verified backup.
- [Remote Storage](applications/remote-storage/README.md) mounts files from an external provider and needs no local pool.

A storage class can outlive individual workloads. Before [removing a pool](resources/storage.chomage.dev/storage-pool.md#remove-a-pool), account for retained volumes as well as running applications.
