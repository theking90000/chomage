# Backup

Connect a [BackupRepository](backup-repository.md), then create one
[Backup](backup.md) per recovery point and one [Restore](restore.md)
per recovery attempt.
Each ordinary PVC request runs once. For recurring snapshots, your automation must create a new Backup name each time. Retention determines what to keep. This version supports Restic
repositories on S3-compatible storage over HTTPS and filesystem volumes.

Before sharing credentials, [configure the cluster identity and operator](../../init-example.md#sync-from-git).

## Installation

```sh
chomage add backup
```

Use the [official repository and chart digest](../README.md#declare-a-package-in-yaml) for the YAML alternative.

```yaml package
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: backup
spec:
  repositoryRef: {name: official}
  chart: backup
  digest: "sha256:<64 hexadecimal characters>"
```

The helper can also connect a repository in the same commit. For upgrades from PV-based requests, finish outstanding operations before switching to PVC names. Replaying a PV name can select unrelated data.

Before setting `spec.sourceNamespace`, upgrade the controller, its ClusterRole
and the [Backup CRD](../../../applications/backup/chart/crds/backups.yaml).
Helm skips existing CRDs on upgrade. An older installation can ignore the
field and select a same-named PVC in the Backup namespace.

### Trust and permissions

Use this version in a trusted cluster. There is no per-repository access
policy. The controller can read PVCs and Secrets, list Pods,
create Secrets, and create and delete Jobs across namespaces.
A user who can submit Backup or
Restore requests can select any repository. Anyone who can create a Backup
can also select a PVC in any namespace. Users able to read Secrets or
run Pods in a participating namespace may access the repository credentials
and all of its snapshots. Restrict write access to the three resources.

## Connect a repository

Use an existing Restic repository or choose a dedicated empty prefix for
a new one. Keep the URL, password and access keys available outside the
cluster for disaster recovery.

Run `chomage add backup` again whenever you want to connect another
repository. Once `Package/backup` exists, the wizard skips chart selection
and goes straight to repository setup.

1. Choose a unique BackupRepository name (`primary` if available). Enter the
   Restic URL, for example `s3:https://s3.example.org/bucket/photos`.
   Keep passwords, access keys and query parameters out of this URL.
2. At **Initialize the Restic repository if missing?**, press Enter for
   verification only. Choose **yes** to set [`initialize: true`](backup-repository.md#initialization).
   This applies until the first successful verification. To protect a rebuilt
   cluster, [pin the verified repository ID](backup-repository.md#preserve-the-identity-across-cluster-loss)
   in Git and disable initialization.
3. At **Create a new Credential?**, choose **no** to enter an existing
   operator-shared [Credential](../../resources/credentials.chomage.dev/credential.md)
   name. The CLI checks that it exists without unlocking or decrypting it.
   The controller verifies access after deployment. Skip to step 6 if you
   reuse a Credential.
4. For a new Credential, accept the default name `backup-<repository name>`
   or choose another. Confirm sharing with the cluster operator and unlock
   your personal identity. This requires a Cluster and its operator key.
5. Paste the new credential in either format below. Input is hidden in
   an interactive terminal. Finish with a blank line. The CLI validates the
   fields, normalizes them to JSON and encrypts the payload for your
   identity and the cluster operator. No plaintext file is needed.
6. Review the declarations, confirm the local commit and push it. Cancelling
   at the review step discards all the proposed changes.

### Credential formats

Paste one `KEY=VALUE` pair per line. Everything after the first `=` is
literal, including spaces, quotes and additional equals signs. Omit shell
quoting and `export`.

```dotenv
RESTIC_PASSWORD=<repository password>
AWS_ACCESS_KEY_ID=<access key>
AWS_SECRET_ACCESS_KEY=<secret key>
```

Alternatively, paste a JSON object with string values on one or more lines.

```json
{
  "RESTIC_PASSWORD": "<repository password>",
  "AWS_ACCESS_KEY_ID": "<access key>",
  "AWS_SECRET_ACCESS_KEY": "<secret key>"
}
```

Both formats require the three fields shown above. Optional fields are
`AWS_SESSION_TOKEN` and `AWS_DEFAULT_REGION`. Omit unused fields. Duplicate
keys, unknown keys and empty values are rejected.

### Generated repository

With the default names and verification only, the wizard creates this declaration.

```yaml
apiVersion: backup.chomage.dev/v1
kind: BackupRepository
metadata:
  name: primary
spec:
  url: s3:https://s3.example.org/bucket/photos
  credentialRef:
    name: backup-primary
```

Wait for the [repository's Ready condition](backup-repository.md#verify-access) before requesting a backup or restore.

## Take a backup

The example requires a bound filesystem claim named `library-disk` in `photos`. Pause writes or use an application-consistent export before publishing if files must agree. The copy reads live files.

```yaml
apiVersion: backup.chomage.dev/v1
kind: Backup
metadata:
  name: library-001
  namespace: photos
spec:
  repository: primary
  source: library-disk
```

Backup [requires a bound filesystem claim](backup.md#source-requirements)
and mounts it read-only. Kubernetes applies the PV's node affinity. An existing writer or
a restrictive access mode may prevent mounting.

Wait for `status.phase: Succeeded` and save the full `status.snapshot`.
Restic tags the snapshot with `backup-<Backup UID>`. If cluster state is
lost, use `restic snapshots --json` with the independently preserved
repository credentials to recover the full ID.

## Restore into an empty claim

Create an unused, empty filesystem PVC in the Restore namespace. Keep other
workloads away until restore finishes. Replace the example ID with the
64-character ID of a successful backup.

```yaml
apiVersion: backup.chomage.dev/v1
kind: Restore
metadata:
  name: recover-library
  namespace: photos
spec:
  repository: primary
  snapshot: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
  destination: recovered-library
```

The controller waits while another active Pod references the destination.
The worker rejects any directory entry, including `lost+found`, before
running Restic with verification enabled and overwriting disabled. These checks do
not lock the PVC against a concurrent writer. A failed restore can leave
partial files. Inspect them and retry with a fresh empty claim.

## Rebuild from Git

1. Prepare a recovery branch before enabling synchronization on a replacement cluster. Omit old Backup and Restore requests, active workloads and automated scheduling. A recreated request runs again even if it succeeded on the previous cluster.
2. Recover the encrypted credentials and the original [repository ID](backup-repository.md#preserve-the-identity-across-cluster-loss). Disable initialization. Verify that the current generation has a True Ready condition and the expected repository ID.
3. With the preserved Restic credentials and repository URL, use `restic snapshots --json --tag chomage-volume=photos/library-disk`. Check the time, source and request tag before selecting the full ID. Reused claim names can share a history.
4. Provision a separate empty destination. If the filesystem root includes `lost+found`, use a class that provides an empty subdirectory, such as a [new local directory](../storage/local-storage-class.md#request-a-new-directory). Repeating the same filesystem provisioning can reproduce the problem.
5. Publish only the new Restore request for that destination. Confirm [successful recovery](restore.md#verify-recovery), snapshot ID, counts and cleanup. Check the restored contents before pointing the workload at the new claim and resuming writes. Preserve the old data until you have verified the application.

## Read the result

For Restores and Backups, the controller saves the
result before removing the worker Job and its Pods. Stream logs during the
operation if you need to keep them. A later Restore of the same claim reuses
the Job name, so use `status.jobUID` to distinguish runs.

Check `status.phase`, `reason`, `warnings`, `jobName` and `podName`.
For pending operations, check PVC binding, Pod events and repository
readiness. For finished Jobs, `startedAt`, `completedAt` and
`durationSeconds` include Job startup time when timestamps are available.
`exitCode` describes the worker and `resticExitCode` describes Restic.
Diagnostic messages omit raw paths and credentials.

`bytesProcessed` and `filesProcessed` come from Restic's summary. Backup
also reports `bytesAdded`, the packed data added after deduplication.
A failed operation without a summary may report zero counts. Treat
`IncompleteSnapshot` (Restic exit 3) as a failure even if a snapshot
ID is present.

Specs are immutable. Use a new request name to retry. Keep completed
requests for their status. Deleting a request removes its owned Job and
can interrupt work. It leaves snapshots and PVC data in place. Removing
a declaration and reapplying it creates a new operation.
