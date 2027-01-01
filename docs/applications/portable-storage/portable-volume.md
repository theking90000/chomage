# PortableVolume

The portable scheduler creates one cluster-scoped record named
`pvc-<PVC UID>`. Its immutable spec pins the claim identity, capacity,
class policy and repository ID. Use a normal filesystem ReadWriteOnce PVC
and set `schedulerName: portable` on its consumers.

```sh
pv=$(kubectl -n default get pvc library -o jsonpath='{.spec.volumeName}')
kubectl get portablevolume "$pv" -o yaml
kubectl -n chomage-portable get backups,restores -l "portable.storage.chomage.dev/volume=$pv"
```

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
