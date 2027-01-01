# Portable Storage

Portable Storage runs a Kubernetes scheduler and a CSI driver for local
filesystem volumes backed by Restic snapshots. A bound PVC and its PV keep
their identity while the writable directory moves between StoragePools.
Applications see a single writable node at a time during normal operation.
This is backup-based recovery. There is no synchronous replication.

Use a disposable cluster first. The driver needs privileged mount access.
Do not enable optimistic recovery for workloads that cannot tolerate two
independent writers.

## Prerequisites and installation

- Use Kubernetes 1.37, matching the scheduler framework in go.mod. The
  node service expects Linux, shared kubelet mount propagation under
  `/var/lib/kubelet`, and StoragePools mounted directly under `/var/mnt`.
  Verify the CSI DaemonSet runs on every receiver. Dedicated tainted
  nodes need appropriate tolerations.
- Install [Backup](../../docs/applications/backup/README.md) 0.2.0 or later
  and Credentials. Upgrade its controller and apply its Backup and Restore
  CRDs before installing this driver. Helm does not update existing CRDs
  on upgrade. Upgrade StoragePool as well so terminating pools keep their
  drain path until the last consumer releases the mount.
  Configure a Ready [BackupRepository](../../docs/applications/backup/backup-repository.md)
  on independent S3-compatible HTTPS storage. Retain its repository ID,
  endpoint, password and access credentials independently of the cluster.
  The controller requests credential delivery to `chomage-portable`.
  The controller grants each receiver read access to the repository
  Secrets for its placements and retained caches. It grants updates to
  individual PortableVolumes only while placed on that node. A Secret
  provides access to its entire repository. Use dedicated repositories
  across trust boundaries.
- Use dedicated writable pools labeled for portable workloads. For shared
  pools, upgrade Local Storage to the accompanying version first. Both
  provisioners must check each other's path reservations. Keep the
  `portable/` subtree private and do not mount it through hostPath.
- Restrict creation and updates of portable resources, pool labels,
  repository credentials and recovery manifests to trusted administrators.
  Treat all eligible machines as trusted. A privileged node compromise
  can expose other workloads and the repository. Restrict access to the
  controller metrics port to your monitoring network.

The repository pipeline builds the executable, image and chart. Install
one chart per cluster through a Package with chart `portable-storage` and
the published digest, or build locally from the repository root and use
an image available on the target nodes.

Set `spec.values.receivers` on the Package to a list of Kubernetes Node
names. Each receiver gets a separate DaemonSet, service account, RBAC
grants and capacity ConfigMap. Keep the receiver listed until all its
placements, caches and pool holds have drained. Replace the sample names
below with the actual Node names.

```sh
docker build -f applications/portable-storage/Dockerfile -t portable:test .
helm upgrade --install portable-storage applications/portable-storage/chart \
  --namespace chomage-system --set image=portable:test --set 'receivers={node-a,node-b}'
kubectl -n chomage-portable rollout status deployment/scheduler
kubectl -n chomage-portable rollout status deployment/controller
kubectl -n chomage-portable rollout status daemonset -l app=portable-node
kubectl get nodes -L portable.storage.chomage.dev/enabled
```

The chart creates a privileged namespace, the CSI registration, external
provisioner and attacher, node registrar, a dedicated scheduler named
`portable`, and two cluster-scoped CRDs. Apply CRD changes separately on
Helm upgrades. The scheduler uses the standard Kubernetes plugins plus
PortableStorage. The primary scheduler continues to run.

## Request storage

Label two eligible pools and declare an immutable class. Use real pool
names and a verified repository.

```sh
kubectl label storagepool pool-a pool-b storage-type=ssd
```

```yaml
apiVersion: storage.chomage.dev/v1
kind: PortableStorageClass
metadata:
  name: portable-ssd
spec:
  poolSelector:
    matchLabels:
      storage-type: ssd
  backup:
    repository: primary
    interval: 1h
    retention: 30d
  reattachPolicy: Strict
  failureTimeout: 10m
  detachDelay: 5m
  cache:
    retention: 72h
  reclaimPolicy: Retain
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: library
spec:
  storageClassName: portable-ssd
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 10Gi
---
apiVersion: v1
kind: Pod
metadata:
  name: reader
spec:
  schedulerName: portable
  containers:
    - name: reader
      image: busybox:1.37
      command: [sleep, "3600"]
      volumeMounts:
        - name: data
          mountPath: /data
  volumes:
    - name: data
      persistentVolumeClaim:
        claimName: library
```

Set `spec.schedulerName: portable` on Pod templates. Alternatively label
an application namespace with `portable.storage.chomage.dev/scheduling=enabled`.
The admission policy routes newly created default-scheduler Pods requesting
**any** PVC or generic ephemeral volume in that namespace to the portable
scheduler. Explicit alternate schedulers stay unchanged. Set the chart
value `namespaceRouting=false` to omit the admission policy and binding.
Do not set `nodeName`. Bypassing the plugin can leave Pods assigned to a
node without a usable reservation. Recreate such Pods after fixing routing.

Only ReadWriteOnce filesystem claims are supported. Pool accounting
reserves advertised bytes against reported total capacity using versioned
pool annotations. Receivers report free and total blocks every five
seconds. New allocations require a sample at most 30 seconds old. The
scheduler groups mounts on the same filesystem per node, counts each
generation including quarantined data, and checks pending writes against
free space again during reservation and before binding. Only an exact,
unexpired cache can offset a new copy. The node rechecks local space.
There are
no directory quotas. Leave headroom for caches, snapshots, restore staging
and unrelated disk usage. The allocator uses a greedy pool choice and
can reject a multi-volume placement requiring a different combination.

## Scheduling and movement

1. The controller publishes a StorageClass with WaitForFirstConsumer
   and Retain. A Pending claim without consumers is expected.
2. The scheduler reads all claims before filtering nodes. It checks active
   placements, current pool readiness, label selectors, capacity and path
   conflicts. A verified cache improves a node's score.
3. Reserve creates or updates a PortableVolume per PVC UID using Kubernetes
   resource versions. A concurrent loser retries. Each Pod UID owns one
   reservation. Unreserve releases failed attempts. Unbound reservations
   expire after ten minutes. PreBind rechecks ownership. Multi-volume
   reservations use rollback rather than a distributed transaction.
4. The CSI provisioner uses the resulting logical handle. The generated
   PV has no temporary node affinity. An attachment request starts node
   preparation. Publication waits for a verified restore or an empty new
   directory under `portable/<namespace>/<handle>/<generation>`.
5. The node records staging and Pod mounts before bind mounting. The driver
   validates namespace, Pod reservation, generation and placement. More
   Pods can join that machine. Incompatible consumers wait in the scheduler.
6. After unpublish, unstage and controller detach, Idle retains placement
   for the grace period. A quick restart on that node reuses the data.
   After the grace period, the controller waits for reservations and
   the old VolumeAttachment to disappear. Detaching blocks new writers. The
   final snapshot must succeed before the controller record becomes
   Detached. A later scheduling cycle selects a new node and generation.
7. Clean caches can be reused with Restic verification. Each node removes
   expired caches even while another node owns the active placement.
   Pool withdrawal accelerates cache eviction. Changing selector labels
   does not prevent an existing owner from draining. Before deletion
   the receiver verifies the repository ID and streams the entire current
   snapshot through Restic. Budget for the read traffic. A failed check
   preserves the copy and sets `CacheEvictionBlocked`. Quarantined copies
   keep a pool hold until an administrator resolves them. At 128 retained
   copies, new placements wait for cleanup.

A keyed queue runs up to four transfers per node, one per volume. Losing
all reservations before successful publication cancels preparation.
A partial restore can resume in the same private generation, including
after a failed placement update. The node periodically compares mount
intents with the actual kubelet targets. An unknown mount state retains
the hold.

## Backup and recovery

Durations accept a single integer and s, m, h or d. Active backups are
live filesystem walks. Files can change during the walk. There is **no
database consistency guarantee**. Use application-native backups or
quiesce writers and wait for the offline final snapshot. A failed transfer
keeps the previous authoritative snapshot. Restic checks snapshot metadata
and repository structure before publication and verifies restored bytes.
Schedule separate repository scrubs with `restic check --read-data`.

The class field `spec.backup.repository` names a cluster-wide
`BackupRepository`. The volume pins the verified repository ID. The
node uses Backup's Restic runner and writes namespaced Backup and Restore
records with `spec.externalVolume.driver` and `spec.externalVolume.handle`. Ordinary PVC Jobs cannot mount a
volume before its own restore or after its final unmount. The node
therefore runs Restic against the generation directory. The CLI is bundled
in the image. No workstation CLI is needed for routine observations.

```sh
kubectl get backups.backup.chomage.dev,restores.backup.chomage.dev -A
kubectl -n chomage-portable get backups,restores -l portable.storage.chomage.dev/volume=pvc-UID -o yaml
```

Look for phase, reason, duration, snapshot, processed bytes and warnings.
Retries reuse the same operation record. The PortableVolume snapshot
pointer determines which completed backup is authoritative.
A pending result is committed with the placement so the controller can
finish reporting after a restart. Keep the Backup records as the retention
index. Deleting a record manually can leave an untracked snapshot.
The controller checks for expired records every minute. It forgets
superseded owned snapshots after `backup.retention` and protects current
recovery points. It retains successful Restore records for seven days and
failed records for 30 days. Schedule repository pruning separately. Interrupted
or superseded transfers can leave untracked snapshots. Inspect them before
manual cleanup. Protect active snapshots from unrelated retention rules.

- **Strict** keeps an uncertain placement blocked. Recover the old node,
  confirm unmount and complete the final backup. If that is impossible,
  fence the old writer and use an explicit recovery claim.
- **Optimistic** revokes the old placement after continuously observed
  node unavailability for the timeout, provided a verified recovery point
  exists. A new Node UID, Ready transition or observation gap longer
  than 15 seconds resets the timeout. A newly scheduled consumer restores
  that snapshot. Recent
  writes may be lost. An isolated node may still write its old directory.
  Reconnection cannot promote the old generation. Preserve divergent
  data separately for operator review. A timeout does not fence hardware.

### Resolve blocked failover

Inspect `status.recoveryBlockers` and the `RecoveryBlocked` condition on
the PortableVolume. An old Pod UID alone sets `PreviousPodPresent` and
allows optimistic recovery to proceed. Kubernetes still controls eviction
and replacement, including StatefulSet identity. The controller requests
deletion only for a matching
revoked generation on the old machine. UID and resourceVersion preconditions
protect replacements. The external attacher still owns its finalizers.

1. Inspect the listed Pods, their owners and the previous node. Wait for
   normal eviction. Isolate the previous writer before any manual force
   deletion. The driver never force-deletes Pods.
2. Check any remaining VolumeAttachment against the PV, node and recorded
   generation. If metadata is missing or different, investigate the CSI
   attacher and its logs. Do not remove finalizers to bypass uncertainty.
3. Wait for blockers to clear. A Pod already bound by another scheduler
   requires recreation for a new scheduling cycle. Verify the replacement
   generation and its data before retiring any quarantined copy.

### Restore to a new claim or rebuilt cluster

Deleting a PVC leaves a Released PV, the retained PortableVolume and
repository data. Recreating the same claim name allocates a different
identity. For deliberate recovery, stop consumers, verify the source
snapshot and preserve it through restoration. Recreate the pool policy
and repository with its original verified ID. Configure the Restic CLI
with the independently saved credentials. Create an unconsumed Pending
PVC with the same requested size and the destination portable class.

```sh
restic snapshots --host pvc-OLD-UID
./recover.sh default library-recovered FULL_SNAPSHOT_ID > recovery.json
kubectl create -f recovery.json
```

Review the manifest before creation. The script needs kubectl, Restic,
jq and Python 3. It checks the encrypted contract, exact byte count,
filesystem RWO mode, class ownership, binding policy and Ready repository
identity before printing a record bound to the target PVC UID. It cannot
replace an existing record with `kubectl create`. Start the new consumer
only after creation. Confirm its files and a new successful backup before
retiring the old claim. Never infer ownership from a reused name.

## Operations

```sh
kubectl get portablestorageclasses,storageclasses
kubectl get portablevolumes
kubectl get portablevolume pvc-UID -o yaml
kubectl get volumeattachments
kubectl describe pod reader
kubectl -n chomage-portable logs deployment/controller -c driver
kubectl -n chomage-portable logs deployment/scheduler
kubectl -n chomage-portable port-forward deployment/controller 9808:9808
```

Inspect `/metrics` for phases, last successful backup timestamps, reservation
counts, uncertain placement and quarantine counts. Alert on old backups,
unreachable placements and prolonged Detaching. For TransferFailed check
pool mounts, free space, repository verification and credential delivery.
Raw Restic output stays out of logs. Resolve the cause and let reconciliation
retry. Do not remove protection finalizers while data or mounts are in use.

For retirement, stop all consumers and confirm Detached and a verified
independent recovery point. Wait for caches and pool holds to drain.
Resolve quarantined generations manually. Delete the released PV only
after review. Remove the PortableVolume retain finalizer and delete the
record explicitly once its data is no longer needed. Removing a class
leaves existing records intact. Keep the driver running until all volumes
have been retired. Uninstalling the chart removes its dedicated namespace.

## Verification

From the repository root, with Restic 0.18.1 on PATH, run

```sh
go test -count=1 ./applications/portable-storage ./applications/storage
go vet ./applications/portable-storage ./applications/storage
helm lint applications/portable-storage/chart --strict --set image=portable:test --set 'receivers={node-a,node-b}'
helm template portable-storage applications/portable-storage/chart --include-crds --set image=portable:test --set 'receivers={node-a,node-b}'
```

On a disposable two-node cluster with the class installed, run
`applications/portable-storage/smoke.sh portable-ssd node-a node-b`.
It verifies co-location, a conflicting consumer waiting before Pod binding,
clean relocation, retained PV identity, restored bytes and final detachment.
The test leaves the claim and backups for inspection. Separately test
node isolation under both policies on expendable data before rollout.
