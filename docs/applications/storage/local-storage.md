# LocalStorage

A cluster-scoped LocalStorage creates one static Kubernetes local PV in a
writable [StoragePool](../../resources/storage.chomage.dev/storage-pool.md).
The [Storage application](README.md) owns the PV. The workload owns its PVC.

```yaml
apiVersion: storage.chomage.dev/v1
kind: LocalStorage
metadata:
  name: photos
spec:
  pool: beacon-data
```

This prepares `photos` under the mount path reported by `beacon-data` and publishes PV `photos`.
To choose the directory, advertised size and PV name, use the following
declaration instead.

```yaml
apiVersion: storage.chomage.dev/v1
kind: LocalStorage
metadata:
  name: photos
spec:
  pool: beacon-data
  path: family/photos
  capacity: 20Gi
  target:
    name: family-photos
```

## Fields

| Field | Contract |
| --- | --- |
| `spec.pool` | Required name of a ready, writable StoragePool. |
| `spec.path` | Relative directory, defaulting to `metadata.name`. Nested paths are allowed. |
| `spec.capacity` | Positive Kubernetes quantity string. Defaults to the pool size recorded at provisioning. |
| `spec.target.name` | Cluster-wide PV name, defaulting to `metadata.name`. |

The specification is immutable. Paths must be distinct within a pool.
A path cannot contain another allocation or be inside one. Absolute paths,
empty components, `.`, `..`, symlinks and nested mounts are rejected.
Keep the pool root and directory hierarchy under trusted control.

**Selecting an existing directory exposes its contents to the claiming workload.**
The worker creates missing directories and leaves existing files, modes and
ownership unchanged. Prepare appropriate permissions for the workload.

Capacity controls claim matching. It provides no quota or reservation.
A request above the pool size is rejected. Several PVs may advertise the
same underlying space and consume more than the disk can hold. A system
pool also shares space with Kubernetes. Monitor free space on the node.

## Use the volume

For the second example, wait for the allocation and create a PVC in the
workload namespace. Set `storageClassName` to the empty string to avoid
the cluster's default class.

```sh
kubectl wait --for=condition=Ready localstorage/photos --timeout=5m
kubectl get pv family-photos
```

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: photos
  namespace: immich
spec:
  volumeName: family-photos
  storageClassName: ""
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 20Gi
```

The PV uses `Filesystem`, `ReadWriteOnce`, `Retain` and the selected Node's
`kubernetes.io/hostname` label. Multiple Pods on that node can share a claim.
An unbound PV can match other compatible classless claims. A name alone
provides no access control. Use the PV name as the source for
[Backup](../backup/backup.md).

## Verification and recovery

Inspect `kubectl get localstorage photos -o yaml`. Check that the Ready
condition's `observedGeneration` matches `metadata.generation`.
`status.machine`, `mountPath`, `persistentVolume` and `capacity` describe the
allocation. The controller records the StoragePool, Node and PV UIDs to
detect replacement.

StoragePool verifies the physical mount. LocalStorage uses its current
`Ready` condition and `status.mountPath`. The worker requires an existing
pool directory and uses Linux `openat2` to avoid symlinks and nested mounts.
If a drive disappears after the readiness check and the mount directory
remains, writes can reach the underlying filesystem. Stop consumers and
finish directory preparation before disconnecting a drive.

The controller keeps the Job as evidence,
rechecking the Kubernetes resources on changes and every 30 seconds. A new
pool readiness transition or loss of the Job triggers a fresh check.
Ready records the last verification. It cannot detect every out-of-band
file change or fence workloads after physical disk removal.

| Ready reason | Action |
| --- | --- |
| `Provisioned` | The directory check succeeded and the PV matches. |
| `PoolNotFound`, `PoolNotReady` or `PoolReadOnly` | Check the pool, Node and unique hostname label. |
| `InvalidSpec` or `InvalidCapacity` | Check the declaration and pool size. |
| `PathConflict` or `VolumeConflict` | Check other allocations, the PV name, identity and claim history. Foreign PVs are never adopted. |
| `DirectoryPending` or `DirectoryFailed` | Inspect the preparation Job and logs in `chomage-storage`. Correct the cause and delete the failed Job to retry. |
| `IdentityMismatch` | Check the original machine, Node, pool and mount path before recovery. |
| `ObservationFailed` | Check the condition message for API and permission failures. |
| `VolumeBound` or `Deleting` | Stop consumers, remove the PVC and wait for cleanup. |
| `Released` | Inspect retained data and the previous claim before explicitly reclaiming the PV. |

## Remove an allocation

Stop consuming Pods and remove the PVC. Kubernetes retains the PV and
its claim history. The controller never clears the claim reference. If
an unclaimed PV disappears, the controller rechecks the directory before
recreating it. A missing PV last observed claimed or released needs review.

Remove the LocalStorage declaration to delete its managed, unbound PV.
The controller waits for the PV and worker Job to disappear before
releasing its hold on the pool. It never requests deletion of the directory
or its files. Reusing the path can expose old data to another workload.

[API definition](../../../applications/storage/chart/crds/localstorages.yaml)
