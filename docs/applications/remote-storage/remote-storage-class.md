# RemoteStorageClass CRD

[Remote Storage](README.md) publishes a Kubernetes StorageClass with the
same name as this [cluster-scoped declaration](../../../applications/remote-storage/chart/crds/remotestorageclasses.yaml).
Run `chomage storage remote-class add` for each class. Repeating
`chomage add remote-storage` after installation also opens the class wizard.

```yaml
apiVersion: storage.chomage.dev/v1
kind: RemoteStorageClass
metadata:
  name: archives
spec:
  remoteRef:
    name: cloud
  basePath: bucket/archives
  pathPolicy: PerClaim
---
apiVersion: storage.chomage.dev/v1
kind: RemoteStorageClass
metadata:
  name: media
spec:
  remoteRef:
    name: cloud
  basePath: bucket/media
  pathPolicy: Shared
```

All three fields are required. Select a ready [RcloneRemote](rclone-remote.md).
Use a relative path up to 1024 characters, without empty segments, dot or
parent segments, dollar signs or surrounding whitespace. Include the bucket
for S3. Use separate prefixes for unrelated classes.

| Policy | Path mounted for a PV named pvc-123 | After deleting and recreating a PVC |
| --- | --- | --- |
| PerClaim (CLI default) | `store:bucket/archives/pvc-123` | A newly provisioned PV gets its own directory |
| Shared | `store:bucket/media` | All claims still see the same directory |

The CSI provisioner substitutes the PV name in `${pv.metadata.name}`.
An empty prefix may become visible only after the first write.
Binding is Immediate and reclamation is Retain.

Optionally set `spec.cacheMode` in Git to `"off"`, `minimal`, `writes` or
`full` before applying. Omitting it uses the rclone default. Disk caches
consume node space and pending writes can be lost when a plugin restarts.

Check `kubectl describe remotestorageclass media`. For RemoteNotReady,
check the referenced configuration. For ClassConflict inspect the existing
StorageClass owner and parameters. The controller never adopts another
class. The spec is immutable. Choose a new name to change the policy.
Removing the declaration removes its owned class and leaves existing PVs intact.
