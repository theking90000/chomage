# StoragePool

A StoragePool makes a directory available at `/var/mnt/<pool-name>` on one
[Machine](../chomage.dev/machine.md). Declare each pool explicitly and choose
**exactly one** of `spec.system` and `spec.existing`. There is no default pool.
The operator never requests partitioning, formatting or resizing. A pool
creates no Kubernetes StorageClass, PersistentVolume or claim.

Run `chomage storage pool add` in a clean infrastructure checkout. Select a
declared Machine, enter a pool name and choose `system` or `existing`. The
helper works offline. Review the local commit, run `chomage doctor` and push
to the branch watched by Flux. The Machine name must match the Kubernetes
Node name and Talos hostname.

## Use system storage

For a single-disk VPS, choose `system`. No partition lookup is needed.

```yaml
apiVersion: storage.chomage.dev/v1
kind: StoragePool
metadata:
  name: beacon-data
spec:
  machine: beacon
  system: {}
```

Talos creates a writable directory at `/var/mnt/beacon-data` on its
`EPHEMERAL` filesystem using a directory-type `UserVolumeConfig`. Multiple
system pools on the same machine have separate directories. They share
space with each other, container images, logs and Kubernetes. There is no
quota or reservation. Filling the disk can disrupt the node.

Data normally survives reboots. **A Talos reset or reinstall can erase it.**
Keep backups on separate storage. Use a fresh pool name to avoid reusing
data left in an old directory.

## Use an existing partition

For an internal data disk or an attached external drive, choose `existing`.
Use an authenticated Talos client to inspect the node. Replace the example
IP with its address.

```sh
talosctl -n 10.68.0.3 get discoveredvolumes -o yaml
```

Find the intended partition by parent disk, size and filesystem. Copy its
`partition_uuid` (GPT PARTUUID). The separate `uuid` identifies the
filesystem. Device paths such as `/dev/sdb1` can change after a reboot.

Choose an unused partition with an ext4, XFS or Btrfs filesystem and a
unique partition UUID. The operator excludes the system disk and any
identified boot disk. Keep separate backups of important data.

Paste the partition UUID into the CLI and choose the mount mode.

```yaml
apiVersion: storage.chomage.dev/v1
kind: StoragePool
metadata:
  name: beacon-media
spec:
  machine: beacon
  existing:
    partitionUUID: 85e817b2-1234-4567-89ab-0123456789ab
  readOnly: true
```

This example mounts the partition read-only at `/var/mnt/beacon-media`.
**A writable mount can change the filesystem root owner to root and its
permissions to 0755.** Choose read-only when examining existing data.

## Fields

| Field | Contract |
| --- | --- |
| `metadata.name` | Cluster-wide pool name and mount directory name. Use a lowercase DNS label up to 34 characters for system pools or 63 for existing partitions. |
| `spec.machine` | Required Machine name. |
| `spec.system` | Empty object. Selects shared machine storage. |
| `spec.existing.partitionUUID` | Required for `existing`. Lowercase GPT partition UUID. Declare each partition once per machine. |
| `spec.readOnly` | Defaults to `false`. Only `existing` supports `true`. |

The specification is immutable. Remove the pool before changing the
machine, source or mount mode. Restrict changes to trusted operators
because a pool changes machine configuration.

## Verify the mount

The operator uses its existing Talos ServiceAccount. It records
`status.hardwareUUID` and `status.filesystemUUID` before applying a
`UserVolumeConfig` (system) or `ExistingVolumeConfig` (existing) without rebooting. It checks the resulting
configuration, device, filesystem, target and mount mode on later passes.
When `Ready=True` and the condition's `observedGeneration` matches
`metadata.generation`, read `status.mountPath`, `status.filesystem` and
`status.capacity` in bytes. For a system pool this
is the total size of the shared backing volume. Do not add capacities
across system pools or interpret them as free space.

| Reason | What to check |
| --- | --- |
| `PartitionMissing` or `WaitingForMount` | Check the Talos mount status. For an existing partition, verify the drive connection and partition UUID. Reconnect the original disk if needed. |
| `ProtectedDisk` or `UnsupportedFilesystem` | Select a supported filesystem on a separate data disk. |
| `DuplicatePartition` or `AmbiguousPartition` | Check for duplicate declarations or attached disks with cloned partition IDs. |
| `VolumeInUse` or `ConfigurationConflict` | Inspect other mounts and Talos volume configuration. The operator refuses to replace an unrelated configuration. |
| `IdentityMismatch` or `FilesystemMismatch` | Compare the recorded identities with the machine and drive before taking recovery action. |
| `ObservationFailed` | Inspect the condition message, Node address, Talos API access and machine configuration. |

Readiness records the last observation. Stop consumers before disconnecting a
drive. Status alone cannot protect in-flight writes against physical removal.

## Share a pool between provisioners

A reservation covers a directory and its descendants. Local and Portable Storage can share a pool when their reserved paths are separate. A parent directory overlaps every reservation below it. Use distinct sibling directories and keep the portable subtree private.

## Remove a pool

During deletion the pool reports `PoolInUse` until consumers release it. Its mount remains available for cleanup. Keep the applications running to release their volumes.

Stop consumers, then remove the StoragePool declaration while the original
machine is reachable. The controller removes its matching Talos document
and waits for both the pool's `MountStatus` and `VolumeStatus` to disappear
before releasing the finalizer. Talos can remove `MountStatus` while it is
still retrying a busy unmount. If deletion stalls at `Unmounting`, check
for consumers that still use the volume.

The operator does not request deletion of files or partitions. Removing a
system pool leaves the shared `EPHEMERAL` filesystem mounted. Keep the
operator running until deletion completes.

[API definition](../../../packages/storagepool/crds/storagepools.yaml)

## StoragePool field reference

`storage.chomage.dev/v1` · Cluster scope · `storagepools`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `machine` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |
| `system` | object | Optional · max keys `0` |
| `existing` | object | Optional |
| `existing.partitionUUID` | string | Required · pattern `^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$` |
| `readOnly` | boolean | Optional · default `false` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `hardwareUUID` | string | — |
| `filesystemUUID` | string | — |
| `filesystem` | string | — |
| `capacity` | string | — |
| `mountPath` | string | — |
| `conditions` | object[] | — |
| `conditions[].type` | string | `Ready` |
| `conditions[].status` | string | `True`, `False`, `Unknown` |
| `conditions[].reason` | string | — |
| `conditions[].message` | string | — |
| `conditions[].observedGeneration` | integer | format `int64` |
| `conditions[].lastTransitionTime` | string | format `date-time` |
