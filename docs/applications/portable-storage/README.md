# Portable Storage

Portable Storage lets a workload recover its local files on another machine from a Restic snapshot. The application keeps the same persistent volume claim (PVC) when the underlying directory moves between pools.
Applications see a single writable node at a time during normal operation.
This is backup-based recovery. There is no synchronous replication.

Use a disposable cluster first. The driver needs privileged mount access.
Do not enable optimistic recovery for workloads that cannot tolerate two
independent writers.

## Installation

```sh
chomage add portable-storage
```

Use the [official repository and chart digest](../README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: portable-storage
spec:
  repositoryRef: {name: official}
  chart: portable-storage
  digest: "sha256:<64 hexadecimal characters>"
```

The portable scheduler targets Kubernetes 1.37. Check your [KubernetesConfiguration](../../resources/kubernetes.chomage.dev/kubernetes-configuration.md) before choosing this application. The current CLI generates 1.38.0 by default. Use Linux nodes, shared kubelet mount propagation under `/var/lib/kubelet` and writable [pools](../../storage.md) under `/var/mnt`. Each eligible machine needs the portable node service and access to a verified [BackupRepository](../backup/backup-repository.md) on independent S3-compatible HTTPS storage. Install [Backup](../backup/README.md) 0.2.0 or later with external volume support.

Trust all eligible machines with the repository. Use dedicated pools, keep their `portable/` directories private and restrict pool labels and recovery declarations to administrators. Optional `spec.values` image overrides include `provisioner`, `attacher` and `registrar`.

## Request storage

1. Declare writable [StoragePools](../../resources/storage.chomage.dev/storage-pool.md)
   with `chomage storage pool add`. For relocation, use at least two
   different machines. In Git, add `storage-type: ssd` under each selected
   pool's `metadata.labels`. Commit the labels before running the wizard.
2. Run `chomage storage portable-class add`, or repeat
   `chomage add portable-storage`. Enter `portable-ssd`, `storage-type=ssd`
   and the name of a declared BackupRepository, for example `primary`.
   Decline Optimistic recovery to use Strict. Confirm the local commit.

The example shows the [PortableStorageClass](portable-storage-class.md)
with defaults spelled out. If you used the wizard, deploy only the PVC and
Pod in the workload namespace. The scheduler creates the
[PortableVolume](portable-volume.md) on first use.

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

## Automatic routing

Set `storageClassName` on the PVC and create it before the Pod. The controller
runs a mutating admission webhook for new Pods using the default scheduler
and a PVC or generic ephemeral volume. It selects `portable` if any claim
uses the `portable.storage.chomage.dev` provisioner. For bound claims it
checks the PV's CSI driver. For a generic ephemeral volume, set the class
in its claim template. Other schedulers are left unchanged.

On upgrade, the webhook replaces namespace label routing. The old
`portable.storage.chomage.dev/scheduling` label has no effect. Existing Pods
keep their scheduler. To disable the webhook, set `spec.values.namespaceRouting`
to `false` on the Package and specify `schedulerName: portable` in Pod specs
or workload Pod templates. Avoid `nodeName`, which bypasses scheduling.

Check the scheduler and the claim in the workload namespace.

```sh
kubectl get pods -o custom-columns=NAME:.metadata.name,SCHEDULER:.spec.schedulerName
kubectl get pvc library
```

If a claim or its class cannot be read, admission returns an error. Workload
controllers retry. For a standalone Pod, retry after the storage objects exist.
If the webhook is unreachable or times out, Kubernetes continues admission
so other workloads can start. A portable claim may then wait for a reservation.
Check the `portable-routing` Service in `chomage-portable` and API server
connectivity to the controller on TCP 8443. Once available, recreate the
affected Pod or restart its Deployment. Keep the PVC.

Only ReadWriteOnce filesystem claims are supported. Eligible machines need recent capacity information and enough free space for all requested volumes. Retained copies, including quarantined data, consume capacity. A current verified cache can reduce the space needed for a restore. There are no directory quotas. Leave headroom for staging, backups and unrelated disk usage.

## Scheduling and movement

A claim waits for its first consumer. The selected machine must satisfy the pool labels, capacity and placement of all the workload's claims. Other consumers of an attached volume must run on the same machine.

After the last consumer leaves, the volume remains idle for the configured delay. A quick restart on that node can reuse its data. Once detaching begins, new writers wait for a successful final snapshot. Another machine can then restore the verified data before admitting the next writer.

Clean cached copies can accelerate recovery. Eviction verifies the current snapshot and can incur a full read from the repository. A failed verification preserves the copy. Quarantined copies hold their pools until resolved. At 128 retained copies, placement waits for cleanup.

## Backup and recovery

Durations accept a single integer and s, m, h or d. Active backups are
live filesystem walks. Files can change during the walk. There is **no
database consistency guarantee**. Use application-native backups or
quiesce writers and wait for the offline final snapshot. A failed transfer
keeps the previous authoritative snapshot. Restic checks snapshot metadata
and repository structure before publication and verifies restored bytes.
Schedule separate repository scrubs with `restic check --read-data`.

The volume pins the repository ID. Its snapshot reference identifies the authoritative recovery point. Preserve the Backup records used for retention.

The controller checks for expired records every minute. It forgets
superseded owned snapshots after `backup.retention` and protects current
recovery points. It retains successful Restore records for seven days and
failed records for 30 days. Schedule repository pruning separately. Interrupted
or superseded transfers can leave untracked snapshots. Inspect them before
manual cleanup. Protect active snapshots from unrelated retention rules.

- **Strict** keeps an uncertain placement blocked. Recover the old node,
  confirm unmount and complete the final backup. If that is impossible,
  fence the old writer and use an explicit recovery claim.
- **Optimistic** can revoke the old placement after continuously observed
  node unavailability for the timeout. A new Node UID, Ready transition
  or observation gap longer than 15 seconds resets the timer. Before
  revocation the controller checks the repository ID, reads the entire
  snapshot and rechecks the outage. If verification fails it keeps the
  placement and retries. Budget for this read in addition to the restore.
  Recent writes may be lost. An isolated node may still write its old
  directory.
  Reconnection cannot promote the old generation. Preserve divergent
  data separately for operator review. A timeout does not fence hardware.

### Resolve blocked failover

Inspect `status.recoveryBlockers` and the `RecoveryBlocked` condition on
the PortableVolume. An old Pod UID alone sets `PreviousPodPresent` and
allows optimistic recovery to proceed. Kubernetes still controls eviction
and replacement, including StatefulSet identity.

1. Inspect the listed Pods, their owners and the previous node. Wait for
   normal eviction. Isolate the previous writer before any manual force
   deletion. The driver never force-deletes Pods.
2. Check any remaining VolumeAttachment against the PV, node and recorded
   generation. If metadata is missing or different, investigate the previous attachment. Do not remove finalizers to bypass uncertainty.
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

The [recovery manifest helper](../../../applications/portable-storage/recover.sh) prepares a record for the new claim UID using the full snapshot ID. Review the generated manifest before including it in the synchronized configuration. Keep consumers stopped until the record exists. Confirm the restored files and a new successful backup before retiring the original.

## Monitor portable volumes

The chart publishes **Portable Storage** in Grafana's **Chomage** folder.
The dashboard uses [Chomage Prometheus](../metrics.md#view-metrics-in-grafana).
Include `chomage-portable` in both Prometheus scraping and
[Grafana discovery](../grafana/discovery.md) if you restrict their scope.
Grafana also needs to watch `chomage-metrics` for the shared data source.
The driver works without either application.

Check volumes by phase, reservations, unreachable placements and quarantined
copies. A volume without a completed backup contributes to **No completed
backup** and has no backup age. A recent backup alone does not establish
that recovery works. If every panel is empty, run
`up{namespace="chomage-portable",pod=~"controller-.+"}` in Explore. The controller
should report 1 before you interpret missing volume series.

The [Volume capacity dashboard](../metrics.md#storage-capacity) shows
available and total bytes on each pool's backing filesystem. The driver
does not report per-claim usage. A missing mount or a sample older than
30 seconds leaves a gap. If volume metrics still appear but all pools are
missing, check the controller logs for errors reading the `capacity`
ConfigMap or listing StoragePools. These measurements do not account for
pending reservations. Two pools on the same filesystem share space.

## Operations

For retirement, stop all consumers and confirm Detached and a verified
independent recovery point. Wait for caches and pool holds to drain.
Resolve quarantined generations manually. Delete the released PV only
after review. Remove the PortableVolume retain finalizer and delete the
record explicitly once its data is no longer needed. Removing a class
leaves existing records intact. Keep the driver running until all volumes
have been retired. Uninstalling the chart removes its dedicated namespace.
