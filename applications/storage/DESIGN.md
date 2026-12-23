# Storage Application design

**Status** — Discussion draft. No implementation. The Backup API, claim authorization, fencing and portable volume integration are provisional.

## 1. Role and design decisions

Storage makes a named dataset available to Kubernetes workloads on one Machine at a time. Local data stays on a designated filesystem. Portable data follows a scheduled consumer through verified backups. Normal application I/O stays on local disk. A move can take as long as a final backup and a restore. There is no synchronous replica.

Use one Storage kind so a dataset has one cluster-wide name and backup reference. Local and portable have different reconciliation rules. Changing between them requires a migration design. StoragePool identifies an existing filesystem that can hold many independent directories. CloudStorage belongs to a separate Application.

### Trace one declaration

A user connects a disk containing an existing photo collection and commits these declarations.

```yaml
apiVersion: storage.chomage.dev/v1
kind: StoragePool
metadata:
  name: archive
spec:
  machine: home
  filesystemUUID: 9d49259a-8cb9-4382-9ec0-e7578636d986
---
apiVersion: storage.chomage.dev/v1
kind: Storage
metadata:
  name: photos
spec:
  local:
    pool: archive
    directory: family/photos
---
apiVersion: storage.chomage.dev/v1
kind: Storage
metadata:
  name: movies
spec:
  local:
    pool: archive
```

Flux syncs the declarations. After bootstrap verifies the Talos mount, Storage resolves two disjoint directories on the same filesystem. An authorized claim for photos exposes only the existing family/photos directory. Its local PersistentVolume (PV) has node affinity for home. Kubernetes schedules the consuming Pod there. Movies gets its own managed directory derived from its name.

Withdrawing movies retires its exposure and preserves its bytes, the mount and photos. Unplugging the disk makes both unavailable. Never create directories on the underlying system disk when the intended mount disappears.

## 2. CRDs and validation

Both are namespaced in `storage.chomage.dev/v1`. Accept declarations only in `chomage-apps`, giving each kind one name space across the cluster. Git owns spec through Flux. Storage owns status. References are names in that namespace. Verify live UIDs and physical identity before acting. Recreating a name cannot adopt retained data, grants or backups.

### StoragePool

`storagepools.storage.chomage.dev` represents one existing filesystem. No formatting, partitioning or aggregation.

| Field | Wire type | Contract |
| --- | --- | --- |
| spec.machine | string | Required Machine name |
| spec.filesystemUUID | string | Required existing filesystem UUID. Require a unique verified match on that Machine |

Both fields are immutable. Reject duplicate claims on the same filesystem, including aliases of system volumes. Verify hardware and filesystem identity across reconnects. A cloned UUID alone cannot authorize adoption. Block removal while referenced or in use. Only bootstrap can withdraw an owned Talos mount after verifying disuse. Never erase the filesystem.

### Storage

`storages.storage.chomage.dev` describes one filesystem dataset. Exactly one variant is required.

```yaml
apiVersion: storage.chomage.dev/v1
kind: Storage
metadata:
  name: database
spec:
  local:
    machine: home
---
apiVersion: storage.chomage.dev/v1
kind: Storage
metadata:
  name: forgejo
spec:
  portable:
    recovery: RequireLatest
```

| Field | Wire type | Contract |
| --- | --- | --- |
| spec.local | object | Fixed location. Exactly one of machine and pool |
| spec.local.machine | string | Machine name. Selects its implicit pool under a dedicated root on Talos EPHEMERAL |
| spec.local.pool | string | StoragePool name. Derive the Machine |
| spec.local.directory | string | Optional existing relative directory within the selected root. Omission selects a managed directory derived from metadata.name |
| spec.portable | object | Scheduler selects an eligible Machine. Initially use its implicit pool |
| spec.portable.recovery | string | RequireLatest by default, or AllowStale after verified fencing |

Location and variant are immutable. A recovery policy edit affects future decisions. No claim of enforced quotas. An explicit directory imports existing data. A typo must fail visibly. Create a default directory only for a proven new allocation. A missing previously allocated directory signals loss. An unrecognized existing directory requires explicit adoption.

Schema checks variants, names, relative paths and enums. Reject absolute paths, empty components, dot segments and reserved managed paths. Collection validation resolves references and rejects equal or nested allocations including defaults. Admission enforces scope, immutability and authority. Recheck conflicts under exclusive allocation control at runtime, including filesystem aliases. Resolve beneath a verified root without following symlinks or crossing mounts, and guard against path replacement through publication. Fail closed if isolation cannot be guaranteed. Flux arrival order cannot authorize initialization or deletion.

### Status

| Field | Wire type | Evidence |
| --- | --- | --- |
| status.observedGeneration | integer (int64) | Last evaluated spec generation |
| status.conditions | array of metav1.Condition keyed by type | Ready on both kinds, BackupReady and Attached on portable Storage |
| status.machine | string, optional | Verified mount host for a pool, fixed host for local data or current exclusive holder for portable data. Clear on verified release |
| status.recoveryPoint | string, optional | Last verified protected immutable recovery point for this dataset. Retain across failed reads |

Pool Ready means the intended filesystem is mounted and usable. Local Ready means the directory and topology are verified for publication. Portable Ready means either safely initialized and available for first use, cleanly detached with a protected restore point, or prepared for use by its current holder with Backup available. Detached is a healthy state. Attached alone proves neither workload health nor backup freshness.

Report missing dependencies as False (PoolUnavailable, DirectoryMissing, BackupUnavailable), transitions as False (FinalBackupPending, Restoring, FencingRequired) and inconclusive reads as Unknown. Preserve last verified facts as historical hints. Require matching observed generations, current dependency identities and fresh observations before acting. A stale controller cannot certify safety. Define provider liveness and evidence expiry before implementation.

## 3. Integration contracts

**Machine and Talos.** Resolve [Machine](../../docs/resources/core/machine.md) in chomage.dev/v1 and verify the corresponding Node and hardware. Talos owns mounts. Evaluate ExistingVolumeConfig from the pinned Talos machinery for importing an existing filesystem. [Bootstrap configuration](../../infrastructure/bootstrap/talosconfig/) needs explicit support and verification before external pools can ship. Storage receives no Talos admin credentials.

**Kubernetes.** Expose core/v1 filesystem PVs with Retain and ReadWriteOnce (RWO), bound only to authorized namespaced PersistentVolumeClaims (PVCs). Multiple Pods on one node may use one claim. A PVC can outlive every consumer. Define who authorizes the target namespace, reserves the claim and prevents other workloads in a shared namespace from accessing it before shipping. A matching name alone grants nothing.

Use native local PV node affinity for fixed storage. For portable storage preserve the same PV and PVC across moves. The scheduler chooses a node, subject to eligibility and ordinary Pod constraints. With an attachable CSI driver, Kubernetes owns storage.k8s.io/v1 VolumeAttachment intent. No handwritten attachment or scheduler extension. RWO and attachment deletion cannot fence an offline writer.

### Backup integration

Storage owns the portable lifecycle. It derives one [BackupStorage](../backup/DESIGN.md#backupstorage) in `backup.chomage.dev/v1` per portable Storage. Local storage works without Backup. A separate user-managed relationship can protect local data. Reject conflicting view grants for a portable dataset. Never rely on Backup inspecting the Storage variant.

Use the verified isolated Backup namespace, illustrated as `chomage-app-backup`, and name the child `storage-<Storage UID>`. Cross-namespace owner references cannot manage this lifetime. Install parent cleanup protection first, verify the live child UID, sourceUID and authorized writer before conditional edits, and retire it explicitly after protected withdrawal. Bind the unique default repository once. Block on conflicting existing bindings. A recreated object needs verified recovery evidence.

Storage must issue narrowly scoped maintenance views for authorized BackupStorage relationships. Bind each to the durable dataset, Storage UID, BackupStorage UID, purpose, node and PVC UID. Give each period of write authority a distinct live view UID. Provide a read-only live view for scheduling, an immutable view of a sealed source for checkpointing and exclusive empty staging for restore. Revoke stale access at mount time. Exclude maintenance readers from workload demand, but drain them before changing the source. Never remount the consumer claim to complete a transfer. The public view issuance and isolation mechanism remains open.

For [forgejo](#storage), Paris has stopped all writers and Storage has verified the seal. The following derived requirement replaces the scheduled one. Storage durably maps the opaque request ID to this dataset, writer epoch, seal and source view before requesting the checkpoint.

```yaml
apiVersion: backup.chomage.dev/v1
kind: BackupStorage
metadata:
  namespace: chomage-app-backup
  name: storage-10fb0f4e-7716-4c7a-b688-2069d59f6724
spec:
  storage: forgejo
  sourceUID: 10fb0f4e-7716-4c7a-b688-2069d59f6724
  suspended: true
  checkpoint:
    id: cp-7f28
    viewUID: 0edb80d9-ea90-42be-8040-b91d61417969
```

| Storage observation | Desired BackupStorage spec and required evidence |
| --- | --- |
| New reservation | Start suspended. Verify Ready, dataset and repository binding independently of a mounted workload. Prove a new dataset before initializing. Missing history never suffices |
| Writable placement prepared | Supply the authorized live view, clear completed requests and set suspended=false. Verify schedule readiness before publication. Associate scheduledPoint only with its verified view and epoch |
| Last workload exits | Block new writers, suspend scheduling, verify scheduled Jobs have drained and seal the source. Request a checkpoint as above. Keep any existing hold |
| Checkpoint protected | Require Protected=True and a receipt echoing the exact checkpoint. Record the accepted point durably. Replace the request with hold set to that point. Verify heldPoint and Ready before releasing ownership |
| Detached | Keep suspended=true and the hold. Require no mounted view. Revalidate the point against the durable accepted lineage before cache reuse |
| Restore needed | Keep suspension and hold. Set restore.id to a stable request ID, restore.point to the accepted full ID and restore.viewUID to fresh staging. Require Restored=True and the exact receipt before accepting staged data |

Verify current generations, UIDs, freshness, repositoryID, dataset and exclusive authority before every transition. Store the accepted lineage independently of Kubernetes status. Only a conditional update for the current writer epoch may advance it. A late scheduled result from Paris cannot supersede Berlin's accepted point. Keep the prior hold until its successor is protected. A crash after accepting a checkpoint but before changing the hold must resume from the durable binding. After restore, persist verified staging identity before clearing the request. Never publish partial data or infer success from a lost receipt.

Storage alone evaluates RequireLatest and AllowStale after verifying fencing. For AllowStale select only an accepted point from the previous authorized lineage, secure its hold and recheck availability before restore. The durable ownership store and recovery binding after cluster loss must be specified before enabling portable writes.

If the API is absent, forbidden, stale or incompatible, surface the specific blocker on Storage. Preserve existing I/O and data. Block new portable publication and clean release until evidence returns. Reconcile when Backup appears or recovers.

### How much CSI is justified?

| Existing capability | What it covers | Remaining question |
| --- | --- | --- |
| [Native local PVs](https://kubernetes.io/docs/concepts/storage/volumes/#local) | Fixed directories and scheduling | Verify mounted filesystem identity at use time, including after disk removal |
| [Local static provisioner](https://github.com/kubernetes-sigs/sig-storage-local-static-provisioner/blob/master/docs/operations.md) | Discover pre-mounted volumes | Directory discovery requires bind mounts. Direct PV derivation may be simpler for known paths |
| [Delayed binding](https://kubernetes.io/docs/concepts/storage/storage-classes/#volume-binding-mode) | Select placement for first use | A bound local PV remains tied to its node |
| [CSI external-attacher](https://github.com/kubernetes-csi/external-attacher) | Translate Kubernetes attachment requests to CSI calls | The backend must enforce exclusive publication and recovery |

Defer a custom driver. First test an existing backend against the handoff below with an unchanged bound claim. If no backend can gate publication and release on these facts, implement only the missing portable CSI controller and node operations. Reuse standard sidecars. Keep long transfers in Backup reconciliation, independent of RPC lifetimes. A CSI driver alone cannot provide fencing.

## 4. Operator and reconciliation

| Owner | Observes | Authorized effect and proof |
| --- | --- | --- |
| Bootstrap and Talos | Pool, Machine, device and mount | Apply approved mount configuration and verify the mounted filesystem |
| Storage controller | Storage, pools, consumers, claims, Backup status | Maintain owned volume exposure, BackupStorage spec and conditions. Verify binding and protection independently |
| Portable attachment owner | Attachment demand, exclusive holder and node evidence | Conditionally grant one writer epoch and release it only on safe handoff |
| Node integration | Filesystem, mounts, writer grant and sealed copies | Prepare private directories, verify restored bytes, publish only under current authority and prove withdrawal |

### Portable handoff and caching

Detachment ends write authority. Eviction removes bytes. These are independent. Retain the last host's clean copy by default. No automatic eviction in the first version.

| Observation | Decision |
| --- | --- |
| First consumer, proven new dataset | Reserve exclusive ownership, prepare an empty allocation and mark it writable before exposure. Unknown history blocks initialization |
| Another Pod still uses the volume on that Machine | Keep the attachment. No final backup |
| Last use ends | Serialize against new publication, block new writers, verify all writable mounts and handles are gone and flush the filesystem. Seal the copy and request one final backup |
| Backup pending or failed | Keep the sealed source and ownership reservation. Retry by stable request identity. No second writer |
| Exact final point protected | Persist a sealed copy record, release ownership conditionally and suspend periodic data backups for this detached dataset |
| Reattach with matching sealed copy | Acquire exclusive reservation, verify current protected point and local integrity, then invalidate the clean marker durably before enabling writes. Transfer no dataset bytes |
| Missing, stale or untrusted copy | Restore the selected point into staging. Verify and publish atomically under the current reservation. Never overlay a live or divergent copy |
| Previous host unreachable | RequireLatest waits for a verified final point and release. AllowStale requires independent fencing and a verified accepted point. Preserve divergent data separately |
| Demand changes during transfer | Recheck demand, holder and lineage before publication. Never expose a partial restore or skip a pending final backup |

A deleted Pod, expired lease or missing VolumeAttachment proves neither quiescence nor fencing. Require positive node evidence and a mechanism preventing stale grants from becoming writable again after reboot. Define the durable conditional ownership store, fencing proof and recovery procedure before allowing cross-node moves.

For example, Paris seals point P7. If Paris is selected again and P7 remains authoritative, only metadata crosses the network. If Berlin has since written and sealed P8, Paris must obtain P8. An incremental transfer is optional and depends on Backup. Never compare wall clocks to decide freshness.

The local record binds durable dataset identity, backing filesystem and directory identity, writer epoch, immutable point and integrity evidence. Store it outside workload access. A matching ID alone cannot detect out-of-band edits. Require a verifiable immutable copy or local integrity verification. A crash after invalidating the marker leaves an untrusted copy. Never infer cleanliness from disuse alone. Detached datasets still need retention protection and repository health checks.

### Watches, drift and recovery

Index by Machine, pool, claim, node and Backup child. Watch status, deletion, mount changes and attachment demand. Resync for external drift and evidence expiry. Batch independent reads. Recheck identities, demand and ownership with fresh reads before writes. After conflict or timeout rediscover current grants, local seals, staging results and Backup acknowledgements. A converged pass writes nothing.

On withdrawal stop new use, drain consumers and complete portable handoff before releasing owned exposure. Install cleanup protection before publication. Retain bytes and recovery points. Never remove foreign claims, format disks or infer withdrawal from failed reads. Controller removal must leave data protected and new grants blocked. Recovery after loss of cluster state requires independent ownership and backup evidence.

## 5. Delivery and authority

Proposed optional Application under `applications/storage/`. Publish an independent chart following the [implementation guide](../../.github/application-design/IMPLEMENT.md). Offline validation and editor transactions use available schemas. Storage checks relationships before acting. Flux syncs approved declarations. Derived PVs, attachments, cache records and BackupStorage requirements stay out of Git.

The [ownership matrix](../../.github/OWNERSHIP.md) and [workload roles](../../integrations/flux/resources/workload.go) do not grant these proposed privileges. Bootstrap must constrain cluster-scoped PV creation, node access and any privileged node plugin. Separate the controller's resource access from node-local filesystem authority. Restrict status writes to owned resources and Backup writes to derived requirements. Admission must bind volume sources, claim targets and node operations to approved allocations. Import authority exposes existing data. Keep it separate from ordinary workload deployment.

Before implementation specify runtime namespaces, ServiceAccounts, exact grants, admission enforcement, capacity reporting and claim lifecycle. Start with implicit local storage. External pools require Talos integration. Portable storage additionally requires Backup, safe fencing and a demonstrated handoff with unchanged PV/PVC identities.

Acceptance cases include two same-node consumers, interrupted final backup, a returning consumer during sealing, same-host reuse with zero payload transfer, stale cache after another host writes, a partitioned writer, an unplugged disk, and loss of controller state after each conditional write.
