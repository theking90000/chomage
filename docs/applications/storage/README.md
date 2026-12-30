# Storage

Use [LocalStorage](local-storage.md) to give a directory on one machine a
stable Kubernetes PersistentVolume (PV) name. Workloads use ordinary
PersistentVolumeClaims (PVCs). Kubernetes schedules them on that machine.

## Install

Update the Chomage operator first. It must support the
[StoragePool consumer finalizer](../../resources/storage.chomage.dev/storage-pool.md#remove-a-pool)
so Talos keeps a pool mounted while a volume uses it. Keep the operator
and Storage running until all LocalStorage deletions have finished.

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
pool mounted writable. The controller stays in `chomage-system`. Protect
LocalStorage declarations and PVs because they can expose existing files.

## Allocate storage

1. If needed, run `chomage storage pool add` to declare a writable
   [StoragePool](../../resources/storage.chomage.dev/storage-pool.md).
   Choose `system` for space on the machine or `existing` for a data partition.
2. Run `chomage storage local add`. Select the pool and enter a LocalStorage
   name. Accept the defaults or supply a relative directory, advertised
   capacity and target PV name.
3. Review the local commit, run `chomage doctor` and push. Check
   `kubectl get localstorages` and `kubectl get pv`.

See the [LocalStorage example](local-storage.md#use-the-volume) to bind a
claim. The data stays on this machine. Configure independent
[backups](../backup/backup.md) for anything you need to recover.
