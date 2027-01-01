# PortableVolume

The portable scheduler creates one cluster-scoped record named
`pvc-<PVC UID>`. Its immutable spec pins the claim identity, capacity,
class policy and repository ID. Use a filesystem ReadWriteOnce PVC with a portable StorageClass.
[Automatic routing](README.md#automatic-routing) selects the scheduler.

Before first scheduling the PVC can be Pending with no record yet.
Once bound, the PVC stays bound across changes of placement.

| Phase | Meaning |
| --- | --- |
| Detached | No current placement. Check ReadyForRelocation before reuse. |
| Reserved | The scheduler has selected a machine and pool. |
| Attaching | The node prepares a directory or verifies a restore. |
| Attached | Consumers can mount on the selected node. |
| Idle | A restart can reuse the placement during the grace period. |
| Detaching | The final backup must succeed before release. |

Inspect `status.placement` for the node, pool and generation.
`status.lastBackup` identifies the authoritative snapshot.
`status.cache` tracks reusable or retiring copies. Quarantined copies
need operator review. `RecoveryBlocked` indicates unresolved placement
checks. `CacheEvictionBlocked` means a recovery point could not be
verified before cleanup.

Deleting and recreating a PVC changes its UID. Follow the
[recovery procedure](README.md#restore-to-a-new-claim-or-rebuilt-cluster)
to restore into a new claim. Keep the driver running during
[retirement](README.md#operations).

[API definition](../../../applications/portable-storage/chart/crds/portablevolumes.yaml)

## Placement and recovery

The scheduler creates this resource with both spec and status. An ordinary claim needs no hand-written PortableVolume. The policy records the class settings at allocation. The placement generation distinguishes successive writers, even when a volume returns to the same machine.

| Observation | Interpretation |
| --- | --- |
| `placement.node`, `pool`, `poolUID` | Machine and specific pool instance selected for this generation. |
| `reservations`, `staged`, `mounts` | Consumers and mounts that can prevent release. |
| `idleSince`, `unreachableSince` | Start of the detach grace period or failure timer. |
| `lastBackup`, `completed` | Snapshot reference and completion information. |
| `cache`, `quarantine` | Retained copies. Isolate a previous writer before resolving a quarantine. |
| `waitingForDetach`, `stalePods`, `recoveryBlockers` | Outstanding checks before another placement. |
| `conditions`, `reason` | Current recovery and cache eviction constraints. |

## PortableVolume field reference

`storage.chomage.dev/v1` · Cluster scope · `portablevolumes`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `class` | string | Required |
| `namespace` | string | Required · pattern `^[a-z0-9-]+$` |
| `claim` | string | Required |
| `uid` | string | Required |
| `bytes` | integer | Required · min `1` · format `int64` |
| `repositoryID` | string | Required · pattern `^[0-9a-f]{64}$` |
| `policy` | object | Required |

Reported fields under `status` for the system-managed record.

| Field | Type | Constraints |
| --- | --- | --- |
| `phase` | string | `Detached`, `Reserved`, `Attaching`, `Attached`, `Idle`, `Detaching` |
| `placement` | object | — |
| `placement.generation` | integer | min `0` · format `int64` |
