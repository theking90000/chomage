# BackupRepository CRD

A BackupRepository connects [Backup](backup.md) and [Restore](restore.md)
requests across all namespaces to a Restic repository.
[Install Backup](README.md#installation) once per cluster. Keep the repository
password and access keys available outside the cluster.

Run `chomage add backup` to [connect a repository](README.md#connect-a-repository).
On the first run, accept the repository setup prompt after chart selection.
Subsequent runs add a repository directly. You can paste a new credential
or reference an existing operator-shared Credential. Answer **yes** to
**Initialize the Restic repository if missing?** to generate this example.

```yaml
apiVersion: backup.chomage.dev/v1
kind: BackupRepository
metadata:
  name: primary
spec:
  url: s3:https://s3.example.org/bucket/photos
  initialize: true
  credentialRef:
    name: backup-primary
```

## Spec

The URL and credential reference are required and immutable. You can add
a repository ID once and disable initialization in the same edit.

| Field | Type | Meaning |
| --- | --- | --- |
| `url` | string | Restic S3 URL with an HTTPS endpoint, bucket and optional prefix. Maximum 2,048 characters. Omit user information, query parameters and fragments. |
| `credentialRef.name` | string | Name of a Chomage [Credential](../../resources/credentials.chomage.dev/credential.md), up to 253 characters. |
| `initialize` | boolean | Optional. Defaults to `false`. Allow initialization until the first successful verification. |
| `repositoryID` | string | Optional. Pin the expected 64-character lowercase hexadecimal Restic repository ID. Cannot be combined with `initialize: true`. |

The [credential payload](README.md#credential-formats) must contain
`RESTIC_PASSWORD`, `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`.
The controller requests an owned Secret in `chomage-system` for the access
check and in each namespace that uses this repository. Requests use the
annotation `credentials.chomage.dev/repository`. Read the
[trust and permissions](README.md#trust-and-permissions) before sharing
a repository.
The operator supplies `data.repository`.

## Initialization

The verification Job first runs `restic cat config`. An accessible repository
passes immediately. Only Restic exit code 10 (repository missing) permits
initialization, and only when `initialize: true`. The Job runs `restic init`
once and then checks access again before reporting `Ready=True`.
A password error, lock, network failure or permission error does not
authorize initialization. Backup and Restore Jobs never initialize repositories.

After the first successful check, the controller keeps the Restic ID in
`status.repositoryID` across failures, restarts and credential rotation.
Once an ID is known, a missing repository fails verification even if
`initialize: true`. Backup and Restore workers also check the ID before
transferring data. A failure appears on the operation that detects it.
The repository condition reflects the last verification Job.

### Preserve the identity across cluster loss

Deleting and recreating the declaration or rebuilding the cluster can
discard status. To prevent initialization in a fresh cluster, copy the
verified ID into `spec.repositoryID` in Git and remove `initialize: true`
in the same commit. Use the full value of `status.repositoryID`.

Snapshot IDs identify individual backups. A pinned ID cannot be changed
or removed from the same declaration.

## Rotate access

Replace the encrypted payload of the existing Credential under the same name. Preserve the Restic password unless you also changed it at the repository. Encrypt for the operator and your recovery identity. A change to the delivered Secret triggers another verification. Confirm the same repository ID and a fresh successful check before revoking the old access keys.

## Upgrade an existing installation

Helm skips updates to definitions in `crds/` by default. Before upgrading
the controller, apply the [BackupRepository definition](../../../applications/backup/chart/crds/backuprepositories.yaml)
from the matching release so Kubernetes retains `status.verifiedJobUID`.
An older definition discards this optional field. The controller can still
verify a live report, but cannot reuse it after Kubernetes removes the Pod.
If you see `MissingReport`, update the definition and rotate the credential
to trigger a fresh check.

## Verify access

Wait for the `Ready` condition before submitting work. If the wait times
out, inspect the condition's `reason` and `message`.

The controller runs an internal Job to check access with `restic cat config`.
A successful check records the repository ID alongside the `Ready` condition.

```yaml
status:
  repositoryID: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
  conditions:
    - type: Ready
      status: "True"
      reason: RepositoryAccessible
      message: Restic opened the repository successfully.
      observedGeneration: 1
      lastTransitionTime: "2026-03-10T12:00:00Z"
```

| Ready | Reason | Meaning or next step |
| --- | --- | --- |
| `Unknown` | `WaitingForCredential` | Check the Credential name and operator access if delivery stalls. |
| `Unknown` | `VerifyingAccess` | The controller is waiting for the access check to finish. |
| `Unknown` | `AwaitingJobCompletion` | Restic verified the repository. Kubernetes has yet to mark the Job complete. |
| `False` | `MissingReport` | No verified report is available for this Job. [Check the installed definition](#upgrade-an-existing-installation) and retry. |
| `True` | `RepositoryAccessible` | Restic opened the repository. |
| `False` | `CredentialConflict` | Check the requested Secret's owner and credential annotation. |
| `False` | `InvalidCredential` or `InvalidPassword` | Check the credential payload or the Restic password. |
| `False` | `InvalidRepository` or `RepositoryNotFound` | Verify the URL and confirm that the repository is initialized. |
| `False` | `RepositoryLost` | The expected repository is missing. Check the storage location and recover the original data. |
| `False` | `RepositoryMismatch` | The discovered or pinned ID differs from the expected ID. Verify the URL and ID before proceeding. |
| `False` | `InitializationFailed` | Check write permissions and inspect the prefix for existing repository data. |
| `False` | `RepositoryLocked` or `VerificationFailed` | Check repository locks, connectivity and access permissions. |

New Backup and Restore Jobs wait for `Ready=True` with `observedGeneration`
matching `metadata.generation`. A change to the requested Secret in
`chomage-system` or pinning the repository ID triggers another check.

`status.verifiedJobUID` identifies the verification that supplied the ID. A previous report cannot establish readiness after the inputs change.
`lastTransitionTime` changes only when the condition switches between
`True`, `False` and `Unknown`.

After fixing a failed check, rotate the credential to trigger verification. Deleting the resource removes its owned Secrets and check Jobs.
The external repository and its snapshots remain available.

[API definition](../../../applications/backup/chart/crds/backuprepositories.yaml)

## BackupRepository field reference

`backup.chomage.dev/v1` · Cluster scope · `backuprepositories`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `url` | string | Required · max length `2048` · pattern `^s3:https://[^/@?# ]+/[^?# ]+$` |
| `initialize` | boolean | Optional · default `false` |
| `repositoryID` | string | Optional · pattern `^[0-9a-f]{64}$` |
| `credentialRef` | object | Required |
| `credentialRef.name` | string | Required · min length `1` · max length `253` · pattern `^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `repositoryID` | string | pattern `^[0-9a-f]{64}$` |
| `verifiedJobUID` | string | — |
| `conditions` | object[] | max items `1` |
| `conditions[].type` | string | `Ready` |
| `conditions[].status` | string | `True`, `False`, `Unknown` |
| `conditions[].reason` | string | — |
| `conditions[].message` | string | — |
| `conditions[].observedGeneration` | integer | min `0` · format `int64` |
| `conditions[].lastTransitionTime` | string | format `date-time` |
