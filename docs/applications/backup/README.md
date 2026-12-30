# Backup

Connect a [BackupRepository](backup-repository.md), then create one
[Backup](backup.md) per recovery point and one [Restore](restore.md)
per recovery attempt.
Each operation runs a Kubernetes Job. This version supports Restic
repositories on S3-compatible storage over HTTPS and filesystem volumes.

## Install

Run `chomage add backup` in your infrastructure checkout. On the first run,
select the chart repository and tag. The CLI resolves the chart digest
and prepares a [Package](../../resources/packages.chomage.dev/package.md).
The published chart pins the worker and controller image.

Choose whether to [connect a repository](#connect-a-repository) in the same
commit. Answer **no** to install only the Package. Either way, review the
proposed declarations and confirm the local commit. Run `chomage doctor`,
review `git show` and push the commit.

```yaml
apiVersion: packages.chomage.dev/v1
kind: Package
metadata:
  name: backup
spec:
  repositoryRef:
    name: official
  chart: backup
  digest: sha256:1111111111111111111111111111111111111111111111111111111111111111
```

The digest above is an example. Keep the one resolved by the CLI.
After pushing, wait for the controller to start.

```sh
kubectl -n chomage-system rollout status deployment/backup
```

One controller in `chomage-system` serves all namespaces. Declare a
cluster-wide BackupRepository once. Submit a Backup in the bound claim’s
namespace or choose a trusted namespace for a temporary claim. Submit a
Restore in the destination PVC’s namespace. The controller creates the Job and requests credential
delivery there automatically. No namespace-specific installation is needed.

### Trust and permissions

Use this version in a trusted cluster. There is no per-repository access
policy. The controller can read PVs, PVCs and Secrets, list Pods,
create Secrets, and create and delete Jobs across namespaces. Temporary claim support
also grants it PVC creation and deletion, PV patch access to release its
own binding, and Backup patch access for cleanup finalizers. A user who can submit Backup or
Restore requests can select any repository. Users able to read Secrets or
run Pods in a participating namespace may access the repository credentials
and all of its snapshots. Restrict write access to the three resources.

Workers run without a service account token. Filesystem workers use root
and DAC_OVERRIDE to read private files. Restore also uses CHOWN and FOWNER.
Kubernetes scheduling, storage access modes and Pod security rules still
apply.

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

The controller requests the `repository` key of an owned Secret using
`credentials.chomage.dev/repository`. An internal Job verifies access to
the repository after credential delivery and again when the Secret in
`chomage-system` changes. Wait for the [Ready condition](backup-repository.md#verify-access)
before submitting a Backup or Restore.

```sh
kubectl wait --for=condition=Ready backuprepositories.backup.chomage.dev/primary --timeout=2m
```

## Take a backup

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

`source` always names a PersistentVolume. For a bound volume, find its name
in the `VOLUME` column of `kubectl -n photos get pvc`. Backup resolves the
claim automatically. For an available, unreserved PV with the `Retain`
reclaim policy, Backup [creates a temporary claim](backup.md#how-backup-selects-a-claim)
and removes it after the Job succeeds or fails. The Job reads the
mounted volume without writing to it. This is a live file copy. Pause writers
or use an application-consistent export when files must agree with one
another. Kubernetes applies the PV's node affinity. An existing writer or
a restrictive access mode may prevent mounting.

```sh
kubectl -n photos get backups.backup.chomage.dev library-001 -o yaml
```

Wait for `status.phase: Succeeded` and save the full `status.snapshot`.
Restic tags the snapshot with `backup-<Backup UID>`. If cluster state is
lost, use `restic snapshots --json` with the independently preserved
repository credentials to recover the full ID.

## Restore into an empty claim

Create an unused, empty filesystem PVC in the same namespace. Keep other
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
running Restic with verification and overwrite disabled. These checks do
not lock the PVC against a concurrent writer. A failed restore can leave
partial files. Inspect them and retry with a fresh empty claim.

## Follow progress

Once the Job starts, follow the worker's JSON logs. For a restore, substitute
`restores.backup.chomage.dev` and the Restore name in the first command.

```sh
job=$(kubectl -n photos get backups.backup.chomage.dev library-001 -o jsonpath='{.status.jobName}')
kubectl -n photos logs -f "job/$job" -c restic
```

The worker emits one line every 10 seconds until Restic finishes. Short
operations may finish before the first line. During quiet periods the worker
repeats the last known counters. Before the first sample, only the operation,
event and elapsed time are available.

```json
{"event":"progress","operation":"Backup","elapsedSeconds":10,"percentage":42,"bytesProcessed":42000,"bytesTotal":100000,"filesProcessed":12,"filesTotal":30,"remainingSeconds":14}
```

Totals and estimates can change as Restic discovers files. A progress value
of 100% can precede verification. Check the resource status for the final
outcome.

## Read the result

For Restores and Backups using temporary claims, the controller saves the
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
