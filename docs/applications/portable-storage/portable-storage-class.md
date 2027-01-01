# PortableStorageClass

This cluster-scoped resource publishes a Kubernetes StorageClass with the
same name, provisioner `portable.storage.chomage.dev`, `WaitForFirstConsumer`
binding and `Retain` reclaim policy. Use a unique name across local and
portable classes. A local class is not required.

```yaml
apiVersion: storage.chomage.dev/v1
kind: PortableStorageClass
metadata:
  name: portable-ssd
spec:
  poolSelector:
    matchLabels: {storage-type: ssd}
  backup:
    repository: primary
```

Run `chomage storage portable-class add` after [installation](README.md).
The wizard accepts comma-separated `key=value` pairs. All labels must
match the same writable pool. The driver requires a Ready
[BackupRepository](../backup/backup-repository.md) before first placement.

| Field under `spec` | Default | Effect |
| --- | --- | --- |
| `poolSelector.matchLabels` | Required | Select candidate StoragePools by metadata labels |
| `backup.repository` | Required | Reference a BackupRepository by name |
| `backup.interval` | `1h` | Time between active recovery points |
| `backup.retention` | `30d` | Keep superseded snapshots for this period |
| `cache.retention` | `72h` | Keep a clean local copy for verified reuse |
| `detachDelay` | `5m` | Allow a local restart before final backup |
| `reattachPolicy` | `Strict` | Require clean release or opt into `Optimistic` recovery |
| `failureTimeout` | `10m` | Continuous unavailability required for Optimistic recovery |
| `reclaimPolicy` | `Retain` | Preserve the volume after claim deletion |

Use a single integer and unit (`s`, `m`, `h`, `d`). Zero is allowed for
the cache and detach delay. Optimistic recovery may lose recent writes
and allow two independent writers. A timeout cannot fence a machine.

The spec is immutable. Create a new class to change the policy for future
claims. Check `status.ready` for publication. Pool and repository health
are checked separately. See the [PVC and Pod example](README.md#request-storage)
and [API definition](../../../applications/portable-storage/chart/crds/portablestorageclasses.yaml).

## PortableStorageClass field reference

`storage.chomage.dev/v1` · Cluster scope · `portablestorageclasses`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `poolSelector` | object | Required |
| `poolSelector.matchLabels` | map | Required · min keys `1` |
| `backup` | object | Required |
| `backup.repository` | string | Required · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |
| `backup.interval` | string | Optional · default `1h` · pattern `^[1-9][0-9]{0,3}[smhd]$` |
| `backup.retention` | string | Optional · default `30d` · pattern `^[1-9][0-9]{0,3}[smhd]$` |
| `reattachPolicy` | string | Optional · `Strict`, `Optimistic` · default `Strict` |
| `failureTimeout` | string | Optional · default `10m` · pattern `^[1-9][0-9]{0,3}[smhd]$` |
| `detachDelay` | string | Optional · default `5m` · pattern `^[0-9]{1,4}[smhd]$` |
| `cache` | object | Optional · default `{}` |
| `cache.retention` | string | Optional · default `72h` · pattern `^[0-9]{1,4}[smhd]$` |
| `reclaimPolicy` | string | Optional · `Retain` · default `Retain` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `reason` | string | — |
| `ready` | boolean | — |
