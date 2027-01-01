# RemoteStorageClass CRD

[Remote Storage](README.md) publishes a Kubernetes StorageClass with the
same name as this [cluster-scoped declaration](../../../applications/remote-storage/chart/crds/remotestorageclasses.yaml).
Run `chomage add remote-storage` for each class. Select an existing remote
or create one in the same commit.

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

Choose `off`, `minimal`, `writes` or `full` in the wizard to set
`spec.cacheMode`. Choosing `default` omits this field and uses the rclone
default. Disk caches consume node space and pending writes can be lost when a plugin restarts.

Run `chomage doctor` to detect names shared by LocalStorageClass,
PortableStorageClass and RemoteStorageClass. Each publishes a cluster-wide
StorageClass, so choose a different name for each declaration.

Check `kubectl describe remotestorageclass media`. For RemoteNotReady,
check the referenced configuration. A missing or confirmed invalid remote causes
the controller to withdraw its managed StorageClass. Once ready, a recreated
remote gets a new Secret and the controller republishes the class for new
claims. Retained PVs still reference their original Secret. For
InventoryIncomplete check [Secret delivery](rclone-remote.md#rotation-and-removal).
For ClassConflict inspect the existing
StorageClass owner and parameters. The controller never adopts another
class. The spec is immutable. Choose a new name to change the policy.
Removing the declaration removes its owned class and leaves existing PVs intact.
