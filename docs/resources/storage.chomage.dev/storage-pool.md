# StoragePool

A StoragePool asks Talos to mount one existing, formatted partition on a
[Machine](../chomage.dev/machine.md). Use it for an internal data disk or an
attached external drive. Each pool requires an explicit declaration. A
machine can have zero or more pools.

The operator never requests partitioning, formatting or resizing. It leaves
Talos system storage alone. A pool supplies a mount on the machine. It
creates no Kubernetes StorageClass, PersistentVolume or claim.

## Choose a partition

Use a machine already running Talos with the Chomage operator installed.
The Machine name must match the Kubernetes Node name and Talos hostname.
Use an authenticated Talos client to inspect the node. Replace the example
IP with its address.

```sh
kubectl get nodes -o wide
talosctl -n 10.68.0.3 get discoveredvolumes -o yaml
```

Find the intended partition by parent disk, size and filesystem. Copy its
`partition_uuid` (GPT PARTUUID). The separate `uuid` identifies the
filesystem. Device paths such as `/dev/sdb1` can change after a reboot.

Choose an unused partition with an ext4, XFS or Btrfs filesystem and a
unique partition UUID. The operator excludes the system disk and any
identified boot disk. Keep separate backups of important data.

## Declare a pool

Run `chomage storage pool add` in a clean infrastructure checkout. Select
a declared Machine, enter a pool name and paste the partition UUID.
Choose the mount mode and review the local commit. The helper works offline
with the identifier you provide. Run `chomage doctor` and push the commit
to the branch watched by Flux.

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

| Field | Contract |
| --- | --- |
| `metadata.name` | Cluster-wide pool name and mount directory name. Use a lowercase DNS label up to 63 characters. |
| `spec.machine` | Required Machine name. |
| `spec.existing.partitionUUID` | Required lowercase GPT partition UUID. Declare each partition once per machine. |
| `spec.readOnly` | Optional boolean. Defaults to `false` for a writable mount. |

The specification is immutable. Remove the pool before changing the
machine, partition or mount mode. Restrict changes to trusted operators
because a pool changes machine configuration.

## Verify the mount

```sh
kubectl get storagepools
kubectl wait --for=condition=Ready storagepool/beacon-media --timeout=2m
kubectl get storagepool beacon-media -o yaml
talosctl -n 10.68.0.3 get mountstatus e-beacon-media -o yaml
```

The operator uses its existing Talos ServiceAccount. It records
`status.hardwareUUID` and `status.filesystemUUID` before applying an
`ExistingVolumeConfig` without rebooting. It checks the resulting
configuration, device, filesystem, target and mount mode on later passes.
When `Ready=True` and the condition's `observedGeneration` matches
`metadata.generation`, read `status.mountPath`, `status.filesystem` and
`status.capacity` (partition size in bytes, independent of free space).

| Reason | What to check |
| --- | --- |
| `PartitionMissing` or `WaitingForMount` | Check the drive connection, partition UUID and Talos mount status. Reconnect the original disk. |
| `ProtectedDisk` or `UnsupportedFilesystem` | Select a supported filesystem on a separate data disk. |
| `DuplicatePartition` or `AmbiguousPartition` | Check for duplicate declarations or attached disks with cloned partition IDs. |
| `VolumeInUse` or `ConfigurationConflict` | Inspect other mounts and Talos volume configuration. The operator refuses to replace an unrelated configuration. |
| `IdentityMismatch` or `FilesystemMismatch` | Compare the recorded identities with the machine and drive before taking recovery action. |
| `ObservationFailed` | Inspect the condition message, Node address, Talos API access and machine configuration. |

Readiness records the last observation. Stop consumers before disconnecting a
drive. Status alone cannot protect in-flight writes against physical removal.

## Remove a pool

Stop consumers, then remove the StoragePool declaration while the original
machine is reachable. The controller removes its matching Talos document
and waits for the mount to disappear before releasing the finalizer. It
leaves the partition and its data on disk. Keep the operator running
until deletion completes.

[API definition](../../../packages/storagepool/crds/storagepools.yaml)
