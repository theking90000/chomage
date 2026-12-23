# Backup Application design

**Status** — Discussion draft. No implementation ships. Backup bundles K8up and uses Restic repositories. The [Storage handoff](storage.md#portable-handoff-and-caching), restricted volume access and proof of a protected recovery point are proposals. Do not enable portable writes on the strength of this document.

## 1. Role and design decisions

A user should be able to protect a named Storage and recover its files with the repository and credentials even after losing the cluster. Backup resolves that relationship into K8up resources. K8up schedules and runs Jobs. Restic owns the repository format, encryption, deduplication, snapshots, integrity checks, restore and retention calculations. Keep ordinary Restic recovery possible without Chomage.

Storage owns placement, exclusive write authority, fencing, sealing, cache validation and publication. Backup owns the evidence that a specific source was protected or restored. Neither a successful Job nor the newest snapshot by date proves a safe handoff. CloudStorage, database dump commands, a general restore UI and a second backup engine are outside this design.

### Trace one declaration

Assume [Storage/photos](storage.md#trace-one-declaration) already exists and the administrator has provisioned an encrypted Restic repository and two [Keys](../../docs/resources/core/key.md). The user commits the following declarations. The endpoint and names are examples.

```yaml
apiVersion: backup.chomage.dev/v1
kind: BackupRepository
metadata:
  name: offsite
spec:
  default: true
  restic:
    s3:
      endpoint: https://s3.example.com
      bucket: home-backups
      credentials: backup-s3
    password: backup-password
  schedule: "0 3 * * *"
  retention:
    daily: 7
    weekly: 4
---
apiVersion: backup.chomage.dev/v1
kind: BackupStorage
metadata:
  name: photos
spec:
  storage: photos
  repository: offsite
```

Flux syncs both declarations. Backup verifies repository identity and authorized access to photos. It derives one K8up Schedule selecting only the approved read-only view. K8up runs the backup at 03:00 UTC. Backup reports the verified repository snapshot for photos. A live file backup can span concurrent writes. A database may need its own consistent export.

Changing the schedule to `0 5 * * *` updates the owned Schedule without moving data. Removing BackupStorage stops future runs and releases access after outstanding Jobs finish. Existing snapshots survive. A failed read of photos authorizes neither retirement nor a backup of an empty directory.

## 2. CRDs and validation

### Shared API conventions

Both kinds are namespaced, served as `backup.chomage.dev/v1` subject to [Registry subgroup delegation #71](https://github.com/theking90000/chomage/issues/71). Use a publisher-controlled group for independent development. Identity is group, kind and name. References below resolve in `chomage-apps`. Bind live relationships to UIDs and durable data to verified repository and dataset identities. Recreating a name never adopts history or grants access.

Git via Flux owns handwritten specs in `chomage-apps`. Storage alone writes derived BackupStorage specs in the isolated Backup namespace, illustrated as `chomage-app-backup`. Admission enforces writer, namespace and field restrictions. Backup alone writes both status subresources. Git cannot reach the derived namespace. A local relationship cannot target portable Storage. Reject competing relationships for the same dataset and repository. Preserve an established binding on conflict.

Structural schemas enforce required fields, DNS label names, enums, ranges and mutually exclusive forms. CLI validation defers unavailable schemas. The editor uses verified established definitions. Backup resolves live references, parses schedules and checks permissions regardless of arrival order. Two individually valid default repositories block new implicit bindings. No compiled Backup validator in the CLI or editor ([#70](https://github.com/theking90000/chomage/issues/70)).

### BackupRepository

`backuprepositories.backup.chomage.dev` names an existing encrypted Restic repository and shared protection defaults. First target an S3-compatible backend supported by the pinned K8up release. This is a backup destination, independent of any mounted cloud filesystem.

| Spec field | Wire type | Contract |
| --- | --- | --- |
| default | boolean | Optional, false. Candidate for newly derived relationships |
| restic.s3.endpoint | string | Required HTTPS origin without user information, query or fragment |
| restic.s3.bucket | string | Required dedicated bucket name. No arbitrary path or environment expansion |
| restic.s3.credentials | string | Required Key name for the approved S3 credential |
| restic.password | string | Required Key name for the existing Restic password |
| schedule | string | Required five-field UTC cron expression supported by K8up |
| retention | object | Optional. Omission retains all snapshots |
| retention.daily, retention.weekly, retention.monthly | integer (int32) | Optional positive counts, at least one when retention is present. Use Restic calendar semantics |

Endpoint and bucket are immutable. Recheck repository ID on credential changes. Refuse aliases of an already managed repository. Never initialize on failed access or missing history. Block repository withdrawal while bound, including detached portable data. Withdrawal revokes runtime access after cleanup and retains the repository, Keys and snapshots.

### BackupStorage

`backupstorages.backup.chomage.dev` is one protection relationship. A user can protect local Storage independently of its lifetime. Portable Storage requires exactly one authoritative relationship. Use the same API with a restricted derived form so users need no second declaration.

| Spec field | Wire type | Contract |
| --- | --- | --- |
| storage | string | Required immutable Storage name |
| repository | string | Required immutable BackupRepository name for local protection. Omit for portable protection |
| sourceUID | string | Derived only, required immutable live Storage UID |
| portable | object | Derived only, required for portable Storage. Atomic replacement of the current requirement |
| portable.dataset | string | Immutable durable dataset identifier verified by Storage |
| portable.epoch | integer (int64) | Nonnegative writer or reservation generation. Reject superseded authority |
| portable.mode | string | One of Prepare, Active, Seal, Detached, Restore |
| portable.viewUID | string | Required only for Active, Seal and Restore. UID of the authorized maintenance PVC |
| portable.seal | string | Required only for Seal. Immutable identity of the quiescent source |
| portable.point | string | Required only for Detached and Restore. Exact protected recovery point |

Resolve the unique default once for a new portable dataset. Preserve the verified binding across default changes and controller restarts. An absent binding after a rebuild requires recovery evidence. Never silently choose another repository. Repository migration is deferred. Withdrawals stop new work and retain recovery points. A portable parent must complete final protection before withdrawing its child.

### Status and freshness

| Status field | Wire type | Evidence |
| --- | --- | --- |
| observedGeneration | integer (int64) | Last evaluated spec generation on either kind |
| conditions | array of metav1.Condition keyed by type | Ready on both, plus Protected, Restored and RetentionBlocked on BackupStorage |
| verifiedAt | string (RFC 3339) | Time of the last successful dependency verification |
| repositoryID | string | Verified Restic repository identity on both kinds |
| repository, storageUID, dataset | strings | Bound repository name, live source UID and durable dataset on BackupStorage |
| recoveryPoint | string | Last accepted full immutable snapshot ID in that repository for that dataset |
| completedAt | string (RFC 3339) | Verified backup completion time, never an ordering rule for handoff |
| receipt | object | Current portable acknowledgement. Echo the exact portable fields and include the verified snapshot ID as recoveryPoint when applicable |

Repository Ready requires authenticated access to the expected repository. BackupStorage Ready means the current requirement is satisfied. Prepare establishes the binding and ability to protect data without waiting for the first mount. Active and local require a working schedule. Protected separately requires a verified current backup, or the exact final point for Seal and Detached. Restore requires verified staging and Restored=True. Never treat Prepare or a running schedule as proof of data protection.

Mark missing dependencies, overdue backups, conflicts and pending transfers False with specific reasons such as NoDefaultRepository, ScheduleMissed, SourceConflict, FinalBackupPending or Restoring. Mark failed observations Unknown. Retain prior facts for diagnosis. Reject stale generations, changed UIDs, expired evidence or mismatched receipts. Proposed maximum evidence age is five minutes with immediate revalidation at handoff. Refresh on expiry and dependency changes. Health checks do not trigger detached data backups.

## 3. Integration contracts

### Portable Storage

Resolve namespaced `storage.chomage.dev/v1` Storage in `chomage-apps`. Storage derives one child named `storage-<Storage UID>` in the Backup namespace. Cross-namespace owner references cannot protect this relationship. Storage holds cleanup protection on its parent, verifies sourceUID on every change and explicitly retires the child. Backup never writes Storage status. Storage maps absent Backup APIs or unavailable protection to BackupUnavailable while preserving existing I/O.

For example, the user commits only the following Storage.

```yaml
apiVersion: storage.chomage.dev/v1
kind: Storage
metadata:
  name: forgejo
spec:
  portable:
    recovery: RequireLatest
```

After the last workload exits on Paris, Storage might maintain this requirement through the Kubernetes API. The identifiers are illustrative.

```yaml
apiVersion: backup.chomage.dev/v1
kind: BackupStorage
metadata:
  namespace: chomage-app-backup
  name: storage-10fb0f4e-7716-4c7a-b688-2069d59f6724
spec:
  storage: forgejo
  sourceUID: 10fb0f4e-7716-4c7a-b688-2069d59f6724
  portable:
    dataset: forgejo-7f28
    epoch: 17
    mode: Seal
    viewUID: 0edb80d9-ea90-42be-8040-b91d61417969
    seal: paris-17-4
```

Each row describes current intent a fresh reconciler can evaluate. No operation queue lives in Git.

| Storage requirement | Backup maintains | What Storage may infer |
| --- | --- | --- |
| Prepare | Verify repository binding, durable history and protection capability without requiring a consumer PVC | A proven new dataset may initialize. Missing history requires recovery |
| Active | One Schedule for the current authorized live view. Verify periodic points against this writer epoch | Live protection is available. The latest accepted periodic point may be stale relative to writes |
| Seal | Suspend scheduled work, drain conflicting Jobs and derive one Backup for the sealed view. Verify and protect the resulting point | Only Protected=True with the exact current receipt permits clean release |
| Detached | Keep the accepted point protected. No data Schedule, mount or new backup | The last host can retain a sealed cache. Matching point and verified local integrity allow reuse with metadata traffic only |
| Restore | Hold the requested point, derive a Restore into isolated empty staging and verify the result | Only a matching Restored receipt permits Storage to publish after rechecking exclusive authority |

If Paris holds P7 and Berlin has since sealed P8, Paris must obtain P8. Incremental transfer is an optimization. A late Paris Job cannot replace P8. On a partition, Storage alone decides whether the previous writer has been fenced. RequireLatest waits for a verified final point. AllowStale permits selecting an earlier accepted point only after fencing. Backup never infers fencing or permission to discard changes from a timeout.

### Volume access and proof

[K8up schedules mounted RWO claims on the consumer node](https://docs.k8up.io/k8up/explanations/backup-pod-scheduling.html) and [mounts backup data read-only](https://github.com/k8up-io/k8up/blob/v2.16.1/operator/backupcontroller/backup_utils.go). ReadWriteOnce permits multiple Pods on one node. It provides no consistent filesystem snapshot. ReadWriteOncePod cannot support this second simultaneous mount.

A PVC is namespaced. An isolated Job cannot mount a workload namespace's PVC by name. Require Storage to expose an authorized, node-constrained read-only view for live and sealed backups and an exclusive writable staging view for restore in the Backup namespace. Discover the core/v1 PVC by a verified Storage-issued binding to dataset, source UID, purpose, node and PVC UID. For local protection the binding must also identify the requesting BackupStorage UID. Storage must expose the binding before Backup reports Active readiness. Storage can prepare the view under its reservation before allowing workload writes. The public view issuance contract remains open. Do not bind a second claim to the same PV, expose host paths or count a maintenance mount as a workload consumer. No view means no transfer. Storage must revoke stale views and enforce access at mount time.

Use [Backup selectors and tags](https://github.com/k8up-io/k8up/blob/v2.16.1/api/v1/backup_types.go) to restrict a run to one protected view and identify its dataset, epoch and request. Verify the selected PVC UID and reject empty or broader selectors. A [K8up Snapshot](https://github.com/k8up-io/k8up/blob/v2.16.1/api/v1/snapshot_types.go) exposes repository, ID, date and paths but lacks the full receipt. Require a trusted result linking the successful run to the full Restic ID, exact source and request, confirmed against repository metadata. Never use a timestamp, path or tag alone. Verify complete readable content against the seal before acknowledging final protection. For [Restore](https://github.com/k8up-io/k8up/blob/v2.16.1/api/v1/restore_types.go) require an exact snapshot ID, source path and verified staged content. Reject fallback to latest.

**Open proof obligation.** Demonstrate these checks with pinned K8up and Restic, including partial reads and interrupted Jobs. Preserve the accepted binding, writer lineage and protected point outside cluster-only status using independently recoverable, authenticated evidence. Specify conditional updates and recovery after losing etcd with Storage before enabling portable mode. If evidence is incomplete, report Unknown and retain the source. Never invent a second repository format.

### Bundled dependencies

Install one version-locked K8up chart dependency with Backup. Pin chart, operator and Job images by digest in the release and test their CRDs together. The links above document the v2.16.1 source examined, without selecting a release pin. Flux establishes reviewed upstream definitions from the approved artifact before the release. [Protected upstream definitions #75](https://github.com/theking90000/chomage/issues/75) blocks installation today. Refuse foreign API owners or another active writer. Never adopt or overwrite them.

Use namespaced `k8up.io/v1` Schedule, Backup, Restore, Check, Prune and Snapshot in the isolated namespace. Backup owns derived requests. K8up owns their status, scheduled children, snapshot observations and batch/v1 Jobs. Require both a scoped watch and enforced RBAC and admission so objects elsewhere cannot trigger execution. Verify the pinned operator supports this confinement before enabling it. An operator namespace setting alone is insufficient.

Upgrade definitions compatibly before replacing the sole writer. Drain old Jobs before changing credentials or selectors. On uninstall stop schedules, settle handoffs, verify retirement of owned Jobs and access, then remove the operator. Retain definitions, external data and recovery credentials. If the controller disappears first, block new transfers, preserve holds and reinstall a compatible owner to finish cleanup.

### Failure and recovery boundaries

The Storage contract above extends the current [Storage draft](storage.md#3-integration-contracts). In particular the proposed derived namespace, view binding and receipt fields need agreement on both sides. A missing Storage API blocks source operations but leaves independent repository checks available. Missing Backup must never block local Storage.

For a new attachment Storage first verifies the accepted point under a fresh reservation. It requests Restore only if local validation fails. After any restore, Storage must observe the exact receipt before replacing the requirement with Active. A crash between those writes leaves the sealed staging result discoverable by view UID. Reuse it only after verification. Losing a receipt cannot authorize publication. Record acceptance durably before acknowledging Seal so that a restart between acknowledgement and Detached cannot regress the accepted point.

## 4. Operator and reconciliation

| Owner | Observes | Authorized writes | Proof |
| --- | --- | --- | --- |
| Repository reconciler | BackupRepository, credential delivery, all bindings and holds, repository identity | Repository status and owned K8up Check and Prune requirements | Verified expected repository, integrity result and preserved required points |
| Protection reconciler | BackupStorage, Storage, views, repository, K8up results | BackupStorage status and owned Schedule, Backup and Restore specs | Exact selection, current receipt and repository or staging verification |
| Bundled K8up | Scoped upstream resources, Pods, PVCs and Jobs | Execution resources, upstream status and snapshots | Completed operation with attributable result |

### Reconciliation decisions

| Observation | Authorized difference |
| --- | --- |
| New valid relationship and proven access | Establish cleanup protection and binding before deriving work. Verify the resulting selector, backend and active schedule |
| Schedule or credential changes | Update only owned fields after checking identity. Drain incompatible work first |
| Seal repeated after timeout | Look up the same request and repository result. Reuse an exact verified success. Never start overlapping work on uncertain evidence |
| Restore interrupted | Keep the point protected. Revalidate staging ownership and isolate partial output. Require fresh empty staging if safe resumption is unproven |
| Demand changes during transfer | Disallow stale publication. Drain the old Job before releasing its view. Preserve successful but superseded snapshots |
| Invalid selectors, conflicting bindings, stale owner or failed reads | Block affected work and report the cause. Preserve data, protections and other repositories |
| Relationship withdrawn | Stop new runs, verify no active writers or restores, release owned views through Storage and retire only owned children. Preserve history |
| Observations match | No write until evidence expires or a dependency changes |

One repository reconciler combines retention requirements. Protect detached and restoring points, outstanding handoffs and withdrawn history until explicit disposition. Require exclusive coordination with all backup and restore work and a verified complete inventory before any destructive operation. A generic scheduled Prune can remove required points. Keep automatic pruning disabled and report RetentionBlocked when retention is requested until scoped Restic selection, durable holds, interruption safety and protection against concurrent changes are demonstrated. Verify actual retained IDs after maintenance. External administrators can still delete data. Report loss and block recovery.

### Watches, drift and recovery

Index by repository, default selection, Storage UID, view UID and request identity. Watch both CRDs, Storage status, view replacement, credential revisions, upstream status and Job completion. Reconcile on deletion, API discovery changes, missed schedules, evidence expiry and bounded periodic repository checks. Batch independent reads. Missing APIs block dependent work. Forbidden reads or an absent controller behind retained CRDs cannot certify success. Requeue on recovery.

Name derived requests deterministically from the relationship UID, operation and immutable request inputs. Use same-namespace owner references only where garbage collection is safe. Explicitly retire cross-namespace effects. Recheck owner UID, resource version, generation, epoch, view and holds before mutation and before acknowledgement. After conflict or uncertain writes rediscover Jobs and repository facts. If a Job completed before status was written, reconstruct the receipt or block on ambiguity. A finalizer can delay deletion while the owner drains work. It cannot preserve external data by itself.

## 5. Delivery and authority

### Installation and release

With an approved [Registry](../../docs/resources/core/registry.md), the proposed installation is one [Application](../../docs/resources/core/application.md). The version is illustrative.

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: backup
spec:
  package:
    registry: chomage
    name: charts/backup
  version: 1.0.0
  namespace: isolated
```

Registry approval alone installs no controller, credentials or grants. Leave the [platform bundle](../../distribution/README.md) unchanged. Under `applications/backup/` keep the Go module, controller, focused tests, chart dependency lock, public definitions in `chart/crds/`, shipped guidance in `docs/` and references in `docs/resources/`. Check standalone builds, lint and render the packaged chart, inspect image pins and permissions, and verify definition ordering. See [publication #69](https://github.com/theking90000/chomage/issues/69) and the [implementation guide](IMPLEMENT.md).

### Authority

The [ownership matrix](../OWNERSHIP.md) keeps Git editing, bootstrap grants and application reconciliation separate. A user or authorized editor publishes the complete collection. Flux applies declarations with its scoped identity. Storage writes portable requirements directly. Neither controller needs Git access. Editing a repository endpoint or dataset reference can export data. Require explicit approval of the source, destination and credential pairing, including resolution of defaults.

Start with isolated provider read and status grants. The following proposed additional rules require administrator approval through bootstrap under [#72](https://github.com/theking90000/chomage/issues/72). Names below denote UID-specific ServiceAccounts in the respective isolated namespaces. Revoke on withdrawal, scope reduction or UID replacement after safe cleanup. Wider upgrades need new approval.

| Subject and scope | Proposed native RBAC and purpose |
| --- | --- |
| Storage runtime in Backup namespace | backup.chomage.dev backupstorages get/list/watch/create/update/patch/delete for its derived requirements |
| Backup runtime in chomage-apps | storage.chomage.dev storages get/list/watch for identity and source state. Patch own Backup CRDs only for cleanup finalizers |
| Backup runtime in Backup namespace | backup.chomage.dev backupstorages get/list/watch, patch finalizers and update/patch status. Get/list/watch core persistentvolumeclaims and batch jobs. Get/list/watch/create/update/patch/delete owned k8up.io schedules, backups, restores, checks and prunes. Get/list/watch k8up.io snapshots |
| K8up operator in Backup namespace | Get/list/watch k8up.io schedules, backups, restores, checks and prunes, update/patch their status subresources. Create/delete scheduled backups, checks and prunes. Get/list/watch/create/update/patch/delete batch jobs. Get/list/watch core pods and persistentvolumeclaims |
| Backup transfer Job in Backup namespace | No API verbs by default. Mount only approved data and credentials. Verify minimum required snapshot reporting permissions before approval |

Admission must restrict finalizer patches to the caller's own entry, enforce owner and view bindings, reserve selectors and prevent arbitrary commands, backend overrides, Pod templates or credential mounts. Check every Job and Pod against approved images and scoped identities. The [upstream executor setup](https://github.com/k8up-io/k8up/blob/v2.16.1/operator/backupcontroller/backup_utils.go) includes a RoleBinding. Do not grant unrestricted binding, Pod exec or cluster access. Resolve the exact K8up ServiceAccount, RoleBinding and status rules against the pinned chart before installation. If confinement fails, keep execution disabled.

### Credentials and recovery

[Opaque Keys #73](https://github.com/theking90000/chomage/issues/73) and [restricted delivery #74](https://github.com/theking90000/chomage/issues/74) are pending. Backup defines the S3 access credential format and separate Restic password. The master identity can recover both. Only an approved delivery identity may decrypt for runtime use. Only approved transfer and verification workloads may receive the required plaintext. Protect workload replacement, exec, Secret projection and Job creation as credential access. Storage sees identities and receipts only.

Rotate through explicit edits. Verify replacement access to the same repository before retiring the previous credential. Changing a Key alone cannot change a repository password. Coordinate password rotation with Restic and preserve a working recovery path. On withdrawal remove projections after draining consumers and revoke provider credentials separately. Never log secrets or create replacement credentials during reconciliation.

After workstation or cluster loss, recover the trusted checkout and Keys, verify provider access, inspect the existing repository independently with Restic and verify dataset lineage before binding replacement UIDs. Keep portable publication blocked when the last accepted point or previous writer's authority is uncertain. File recovery into separate empty storage remains possible even when automatic resumption is unsafe.

### Acceptance checks

1. Install one chart, reject conflicting upstream ownership and prove that an out-of-scope request, forged selector or replacement UID cannot launch a transfer or read credentials.
2. Protect one live RWO dataset beside an unrelated claim. Verify same-node read-only access, actual restored files, schedule drift repair and a write-free second pass.
3. Interrupt sealing after upload and before acknowledgement. Reject partial backups, an earlier scheduled point and late results from an old epoch. Retry without overlapping Jobs.
4. Detach at P7, reuse the intact cache with no payload transfer, then restore P8 into clean staging after another host writes. Refuse an unavailable point and a partitioned writer without fencing.
5. Exercise retention and withdrawal during restore, then recover with only the trusted checkout, master password and surviving repository. Verify no protected snapshot disappeared.

Schemas and chart rendering can be tested independently. Local protection needs confined K8up execution, credential delivery and a verified source view. Portable protection additionally needs durable handoff evidence, fencing and verified staging. Pruning remains independently gated.
