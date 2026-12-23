# Backup Application design

**Status** — Discussion draft. No implementation ships. Backup bundles K8up and uses Restic repositories. Restricted volume access and proof of a protected recovery point remain open.

## 1. Role and design decisions

A user should be able to protect a named Storage and recover its files with the repository and credentials even after losing the cluster. Backup resolves that relationship into K8up resources. K8up schedules and runs Jobs. Restic owns the repository format, encryption, deduplication, snapshots, integrity checks, restore and retention calculations. Keep ordinary Restic recovery possible without Chomage.

Backup verifies what it copied and where it restored it. The caller decides when a source is consistent, which point to recover and when a destination can serve consumers. A successful Job or snapshot date alone cannot establish that a specific request succeeded. Database dump commands, a general restore UI and a second backup engine are outside this design.

### Trace one declaration

Assume [Storage/photos](../storage/DESIGN.md#trace-one-declaration) already exists and the administrator has provisioned an encrypted Restic repository and two [Keys](../../docs/resources/core/key.md). The user commits the following declarations. The endpoint and names are examples.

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

Git via Flux owns handwritten specs in `chomage-apps`. Authorized controllers write derived BackupStorage specs in the isolated Backup namespace, illustrated as `chomage-app-backup`. Admission enforces writer, namespace and field restrictions. Backup alone writes both status subresources. Git cannot reach the derived namespace. Bind each derived object to one approved caller identity and parent UID. Reject competing relationships for the same dataset and repository. Preserve an established binding on conflict.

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

Endpoint and bucket are immutable. Recheck repository ID on credential changes. Refuse aliases of an already managed repository. Never initialize on failed access or missing history. Block repository withdrawal while bound, including outstanding holds. Withdrawal revokes runtime access after cleanup and retains the repository, Keys and snapshots.

### BackupStorage

`backupstorages.backup.chomage.dev` is one protection relationship. Users describe ongoing protection in Git. Authorized controllers can also maintain short-lived requirements on their own relationships. A checkpoint, a hold and a restore have distinct effects. None requires Backup to know why the caller needs it.

| Spec field | Wire type | Contract |
| --- | --- | --- |
| storage | string | Required immutable Storage name |
| repository | string | Immutable BackupRepository name. Required in Git. Omission on a derived relationship selects the unique default |
| sourceUID | string | Required immutable live Storage UID on derived relationships |
| suspended | boolean | Default false. Suppress scheduled data backups only |
| checkpoint | object | Optional derived requirement with id and viewUID, both nonempty strings. Protect this immutable read-only source |
| hold | string | Optional derived requirement. Retain this exact full snapshot ID for the bound dataset and repository |
| restore | object | Optional derived requirement with id, point and viewUID, all nonempty strings. Restore that exact snapshot into the authorized empty destination |

Resolve the default once. Preserve the verified binding across controller restarts and default changes. Missing evidence after a rebuild requires explicit recovery binding. Never silently migrate repositories. Reject sourceUID, checkpoint, hold and restore in Git. Withdrawal stops future work and retains history.

Checkpoint and restore are mutually exclusive atomic objects and require suspended=true. Treat id as an opaque caller-selected identifier scoped to the relationship UID. Bind it irrevocably to the operation, dataset, repository and exact inputs. Reject reuse with different inputs. Removing a request never undoes a completed transfer. The caller must observe the matching receipt before clearing a requirement it depends on.

A hold can coexist with either request or scheduled backups. Verify dataset membership before accepting a point. Protect new points before releasing old holds. Keep request results and in-flight restore sources protected independently until the caller has durably taken over protection or explicitly released it. Uncertain withdrawal preserves the hold.

### Status and freshness

| Status field | Wire type | Evidence |
| --- | --- | --- |
| observedGeneration | integer (int64) | Last evaluated spec generation on either kind |
| conditions | array of metav1.Condition keyed by type | Ready on both, plus Protected, Restored and RetentionBlocked on BackupStorage |
| verifiedAt | string (RFC 3339) | Time of the last successful dependency verification |
| repositoryID | string | Verified Restic repository identity on both kinds |
| repository, storageUID, dataset | strings | Bound repository name, live source UID and durable dataset on BackupStorage |
| recoveryPoint | string | Last accepted full immutable snapshot ID in that repository for that dataset |
| completedAt | string (RFC 3339) | Verified backup completion time, never proof of request identity |
| receipt | object | For the current request only, echo checkpoint or restore verbatim and include recoveryPoint (string). Bind the result to the relationship UID, observed generation, dataset and repositoryID |
| heldPoint | string | Verified snapshot covered by the current explicit hold |
| scheduledPoint | object | Last verified scheduled result with recoveryPoint and source viewUID (strings). Preserve separately from explicit request results |

Repository Ready requires authenticated access to the expected repository. BackupStorage Ready requires a verified binding, the requested schedule state, any hold and any requested transfer. Suspended with no transfer requires no mounted view. Protected=True requires evidence for the current checkpoint, held point or scheduled result as applicable. Restored=True requires verified staging for the exact restore. Check receipt and heldPoint separately when both are requested. Clear obsolete acknowledgements when inputs change.

Report NoDefaultRepository, ScheduleMissed, SourceConflict, CheckpointPending or Restoring as False on the affected condition. Report failed observations as Unknown. Retain prior facts only for diagnosis. Reject stale generations, changed UIDs, expired evidence or mismatched receipts. Proposed maximum evidence age is five minutes with immediate revalidation before acknowledgement. Health checks never start data backups.

## 3. Integration contracts

### Sources and maintenance views

Resolve namespaced `storage.chomage.dev/v1` Storage in `chomage-apps` for identity and authorized data access only. Do not inspect its placement policy. A missing source blocks transfers but leaves repository checks and existing holds intact. The proposed [view contract](../storage/DESIGN.md#backup-integration) must bind the dataset, source and relationship UIDs, purpose, node and core/v1 PVC UID. Require a live read-only view for scheduling, an immutable read-only view for a checkpoint or exclusive empty staging for restore. Verify access at mount time. Never use a host path or bind a second claim to the same PV.

[K8up schedules mounted RWO claims on the consumer node](https://docs.k8up.io/k8up/explanations/backup-pod-scheduling.html) and [mounts backup data read-only](https://github.com/k8up-io/k8up/blob/v2.16.1/operator/backupcontroller/backup_utils.go). ReadWriteOnce allows multiple Pods on one node but provides no consistent snapshot. ReadWriteOncePod prevents a second simultaneous mount. Jobs in the isolated namespace need their own authorized views because PVCs are namespaced.

### Transfer evidence

Use [Backup selectors and tags](https://github.com/k8up-io/k8up/blob/v2.16.1/api/v1/backup_types.go) to restrict a run to one view and identify its dataset and request. Verify the selected PVC UID and reject empty or broader selectors. A [K8up Snapshot](https://github.com/k8up-io/k8up/blob/v2.16.1/api/v1/snapshot_types.go) exposes repository, ID, date and paths but lacks the full receipt. Confirm the exact run, immutable source and full Restic ID against repository evidence. Never rely on a timestamp, path or tag alone. Verify complete readable content against the immutable source before acknowledging a checkpoint. For [Restore](https://github.com/k8up-io/k8up/blob/v2.16.1/api/v1/restore_types.go) verify the full ID, path and staged contents. Reject fallback to latest.

**Open proof obligation.** Demonstrate these checks with pinned K8up and Restic, including partial reads and interrupted Jobs. Preserve bindings, request results and holds beyond cluster-only status using independently recoverable, authenticated evidence. Specify conditional updates and recovery after losing etcd before enabling these operations. If evidence is incomplete, report Unknown and retain protections. Never invent a second repository format.

### Bundled dependencies

Install one version-locked K8up chart dependency with Backup. Pin chart, operator and Job images by digest in the release and test their CRDs together. The links above document the v2.16.1 source examined, without selecting a release pin. Flux establishes reviewed upstream definitions from the approved artifact before the release. [Protected upstream definitions #75](https://github.com/theking90000/chomage/issues/75) blocks installation today. Refuse foreign API owners or another active writer. Never adopt or overwrite them.

Use namespaced `k8up.io/v1` Schedule, Backup, Restore, Check, Prune and Snapshot in the isolated namespace. Backup owns derived requests. K8up owns their status, scheduled children, snapshot observations and batch/v1 Jobs. Require both a scoped watch and enforced RBAC and admission so objects elsewhere cannot trigger execution. Verify the pinned operator supports this confinement before enabling it. An operator namespace setting alone is insufficient.

Upgrade definitions compatibly before replacing the sole writer. Drain old Jobs before changing credentials or selectors. On uninstall stop schedules, drain transfers, verify retirement of owned Jobs and access, then remove the operator. Retain definitions, external data and recovery credentials. If the controller disappears first, block new transfers, preserve holds and reinstall a compatible owner to finish cleanup.

## 4. Operator and reconciliation

| Owner | Observes | Authorized writes | Proof |
| --- | --- | --- | --- |
| Repository reconciler | BackupRepository, credential delivery, all bindings and holds, repository identity | Repository status and owned K8up Check and Prune requirements | Verified expected repository, integrity result and preserved required points |
| Protection reconciler | BackupStorage, Storage, views, repository, K8up results | BackupStorage status and owned Schedule, Backup and Restore specs | Exact selection, current receipt and repository or staging verification |
| Bundled K8up | Scoped upstream resources, Pods, PVCs and Jobs | Execution resources, upstream status and snapshots | Completed operation with attributable result |

### Reconciliation decisions

| Observation | Authorized difference |
| --- | --- |
| New valid relationship and proven access | Establish cleanup protection and binding before deriving work. Verify the resulting selector, backend and requested scheduling state |
| Schedule or credential changes | Update only owned fields after checking identity. Drain incompatible work first |
| Suspension requested | Withdraw the owned Schedule and verify no scheduled Jobs can still access the source. Keep repository checks and holds |
| Checkpoint or restore requested | Verify suspension and the current view, protect restore inputs, derive one K8up Backup or Restore and acknowledge only verified results |
| Checkpoint repeated after timeout | Look up the same request and repository result. Reuse an exact verified success. Never start overlapping work on uncertain evidence |
| Restore interrupted | Keep the point protected. Revalidate staging ownership and isolate partial output. Require fresh empty staging if safe resumption is unproven |
| Demand changes during transfer | Ignore stale completions. Drain the old Job before releasing its view. Preserve successful but superseded snapshots |
| Invalid selectors, conflicting bindings, stale owner or failed reads | Block affected work and report the cause. Preserve data, protections and other repositories |
| Relationship withdrawn | Stop new runs, verify no active writers or restores, release owned views through Storage and retire only owned children. Preserve history |
| Observations match | No write until evidence expires or a dependency changes |

One repository reconciler combines retention requirements. Protect explicit holds, request results, in-flight restores and withdrawn history until explicit disposition. Require exclusive coordination with all backup and restore work and a verified complete inventory before any destructive operation. A generic scheduled Prune can remove required points. Keep automatic pruning disabled and report RetentionBlocked when retention is requested until scoped Restic selection, durable holds, interruption safety and protection against concurrent changes are demonstrated. Verify actual retained IDs after maintenance. External administrators can still delete data. Report loss and block recovery.

### Watches, drift and recovery

Index by repository, default selection, Storage UID, view UID and request identity. Watch both CRDs, source identity, view replacement, credential revisions, upstream status and Job completion. Reconcile on deletion, API discovery changes, missed schedules, evidence expiry and bounded periodic repository checks. Batch independent reads. Missing APIs block dependent work. Forbidden reads or an absent controller behind retained CRDs cannot certify success. Requeue on recovery.

Name derived requests deterministically from the relationship UID, operation and immutable request inputs. Use same-namespace owner references only where garbage collection is safe. Explicitly retire cross-namespace effects. Recheck owner UID, resource version, generation, request inputs, view and holds before mutation and before acknowledgement. After conflict or uncertain writes rediscover Jobs and repository facts. If a Job completed before status was written, reconstruct the receipt or block on ambiguity. A finalizer can delay deletion while the owner drains work. It cannot preserve external data by itself.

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

Registry approval alone installs no controller, credentials or grants. Leave the [platform bundle](../../distribution/README.md) unchanged. Under `applications/backup/` keep the Go module, controller, focused tests, chart dependency lock, public definitions in `chart/crds/`, shipped guidance in `docs/` and references in `docs/resources/`. Check standalone builds, lint and render the packaged chart, inspect image pins and permissions, and verify definition ordering. See [publication #69](https://github.com/theking90000/chomage/issues/69) and the [implementation guide](../../.github/application-design/IMPLEMENT.md).

### Authority

The [ownership matrix](../../.github/OWNERSHIP.md) keeps Git editing, bootstrap grants and application reconciliation separate. A user or authorized editor publishes the complete collection. Flux applies declarations with its scoped identity. Authorized callers write derived requirements directly. Neither controller needs Git access. Editing a repository endpoint or dataset reference can export data. Require explicit approval of the source, destination and credential pairing, including resolution of defaults.

Start with isolated provider read and status grants. The following proposed additional rules require administrator approval through bootstrap under [#72](https://github.com/theking90000/chomage/issues/72). Names below denote UID-specific ServiceAccounts in the respective isolated namespaces. Revoke on withdrawal, scope reduction or UID replacement after safe cleanup. Wider upgrades need new approval.

| Subject and scope | Proposed native RBAC and purpose |
| --- | --- |
| Storage runtime in Backup namespace | backup.chomage.dev backupstorages get/list/watch/create/update/patch/delete for its derived requirements |
| Backup runtime in chomage-apps | storage.chomage.dev storages get/list/watch for identity and view resolution. Patch own Backup CRDs only for cleanup finalizers |
| Backup runtime in Backup namespace | backup.chomage.dev backupstorages get/list/watch, patch finalizers and update/patch status. Get/list/watch core persistentvolumeclaims and batch jobs. Get/list/watch/create/update/patch/delete owned k8up.io schedules, backups, restores, checks and prunes. Get/list/watch k8up.io snapshots |
| K8up operator in Backup namespace | Get/list/watch k8up.io schedules, backups, restores, checks and prunes, update/patch their status subresources. Create/delete scheduled backups, checks and prunes. Get/list/watch/create/update/patch/delete batch jobs. Get/list/watch core pods and persistentvolumeclaims |
| Backup transfer Job in Backup namespace | No API verbs by default. Mount only approved data and credentials. Verify minimum required snapshot reporting permissions before approval |

Admission must restrict finalizer patches to the caller's own entry, enforce owner and view bindings, reserve selectors and prevent arbitrary commands, backend overrides, Pod templates or credential mounts. Check every Job and Pod against approved images and scoped identities. The [upstream executor setup](https://github.com/k8up-io/k8up/blob/v2.16.1/operator/backupcontroller/backup_utils.go) includes a RoleBinding. Do not grant unrestricted binding, Pod exec or cluster access. Resolve the exact K8up ServiceAccount, RoleBinding and status rules against the pinned chart before installation. If confinement fails, keep execution disabled.

### Credentials and recovery

[Opaque Keys #73](https://github.com/theking90000/chomage/issues/73) and [restricted delivery #74](https://github.com/theking90000/chomage/issues/74) are pending. Backup defines the S3 access credential format and separate Restic password. The master identity can recover both. Only an approved delivery identity may decrypt for runtime use. Only approved transfer and verification workloads may receive the required plaintext. Protect workload replacement, exec, Secret projection and Job creation as credential access. Storage sees identities and receipts only.

Rotate through explicit edits. Verify replacement access to the same repository before retiring the previous credential. Changing a Key alone cannot change a repository password. Coordinate password rotation with Restic and preserve a working recovery path. On withdrawal remove projections after draining consumers and revoke provider credentials separately. Never log secrets or create replacement credentials during reconciliation.

After workstation or cluster loss, recover the trusted checkout and Keys, verify provider access, inspect the existing repository independently with Restic and verify dataset lineage before binding replacement UIDs. Block automated transfer when binding evidence is uncertain. File recovery into separate empty storage remains possible even when automatic resumption is unsafe.

### Acceptance checks

1. Install one chart, reject conflicting upstream ownership and prove that an out-of-scope request, forged selector or replacement UID cannot launch a transfer or read credentials.
2. Protect one live RWO dataset beside an unrelated claim. Verify same-node read-only access, actual restored files, schedule drift repair and a write-free second pass.
3. Interrupt a checkpoint after upload. Reject partial backups, unrelated scheduled results and reused IDs with different inputs. Retry without overlapping Jobs.
4. Suspend scheduling while holding P7. Restore P8 into clean staging without losing P7. Refuse an unavailable point or replaced destination.

5. Exercise retention and withdrawal during restore, then recover with only the trusted checkout, master password and surviving repository. Verify no protected snapshot disappeared.

Schemas and chart rendering can be tested independently. Scheduled protection needs confined K8up execution, credential delivery and a verified source view. Checkpoints and restores additionally need durable results and verified content. Pruning remains independently gated.
