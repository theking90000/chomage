# LocalStorageClass

A cluster administrator selects a writable
[StoragePool](../../resources/storage.chomage.dev/storage-pool.md). Storage
publishes a Kubernetes StorageClass with the same name as the LocalStorageClass.
Applications request space through ordinary PersistentVolumeClaims (PVCs).

```yaml
apiVersion: storage.chomage.dev/v1
kind: LocalStorageClass
metadata:
  name: local-ssd
spec:
  pool: beacon-data
  basePath: applications
```

Only `pool` is required. The optional `basePath` is relative to the pool root
and defaults to that root. The specification is immutable. Use a new class
name to change policy. Kubernetes garbage collection removes the generated
StorageClass when you delete its LocalStorageClass. Existing PVs survive.

Storage uses the pool's current Ready condition, machine, mount path and
capacity. It derives allowed topology from the Node's unique
`kubernetes.io/hostname` label. Check both resources before using the class.

A class owned by someone else or with incompatible settings reports
`ClassConflict`. Resolve the conflict before using the name. A missing,
read-only or unavailable pool blocks new provisioning.

## Request a new directory

Set the application's storage class to `local-ssd` or create a claim directly.

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: library
spec:
  storageClassName: local-ssd
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 10Gi
```

With `WaitForFirstConsumer`, the claim normally stays Pending until a Pod
uses it. Let the scheduler select the node. Setting `spec.nodeName` on
the consuming Pod bypasses scheduling and can leave the claim pending.

After node selection a worker creates `applications/pvc-<PVC UID>` under
the pool mount. Storage publishes a local Filesystem PV prebound to this
claim with node affinity and `Retain`. Kubernetes completes binding. Pods
using that PV must run on the pool's node. If the node is unavailable,
the data does not move to another machine.

Storage supports plain ReadWriteOnce filesystem claims. The requested size
must fit the pool's total capacity. It is an advertised size for binding,
without a quota or space reservation. Monitor actual disk usage.

## Use an existing directory

For a drive containing `/photos/vacation`, add this annotation when you
create the claim. The path starts at the pool root, independent of `basePath`.

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: vacation
  annotations:
    storage.chomage.dev/existingPath: photos/vacation
spec:
  storageClassName: local-ssd
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 10Gi
```

The worker checks the path with a read-only mount. A missing directory
fails verification. The workload can write to the directory once bound.
Keep the directory hierarchy trusted. The worker rejects absolute paths,
empty or dot components, symlinks and nested mounts. It leaves existing
permissions and files intact. Do not edit the path after requesting storage.

**Only allow trusted PVC writers.** Anyone allowed to request this class
can select existing data anywhere in the pool. The annotation grants no
namespace isolation. Enforce access through cluster policy before allowing
other users to create or edit claims.

## Retention and disk safety

StoragePool verifies the physical mount.
A drive disappearing after the check can expose the underlying filesystem.
Stop consumers before disconnecting a drive.

Storage reserves paths across classes on the same pool. Equal, parent and
child paths conflict, including during preparation and while a PV is
Released. Deleting a PVC leaves its PV, claim history, files and pool hold
intact. To reuse that directory, stop consumers, verify the released PV
and its data, then remove the PV explicitly and request its relative path
with `existingPath`. Storage never deletes PVs or files. Keep Storage running
until worker cleanup and pool hold removal finish. Removing the pool first
leaves it waiting for its consumers.

[API definition](../../../applications/storage/chart/crds/localstorageclasses.yaml)

## LocalStorageClass field reference

`storage.chomage.dev/v1` · Cluster scope · `localstorageclasses`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `pool` | string | Required · max length `63` · pattern `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` |
| `basePath` | string | Optional · max length `1024` · pattern `^[^/\x00]+(/[^/\x00]+)*$` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `conditions` | object[] | — |
| `conditions[].type` | string | `Ready` |
| `conditions[].status` | string | `True`, `False`, `Unknown` |
| `conditions[].reason` | string | — |
| `conditions[].message` | string | — |
| `conditions[].observedGeneration` | integer | format `int64` |
| `conditions[].lastTransitionTime` | string | format `date-time` |
