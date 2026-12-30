# BackupRepository CRD

A BackupRepository connects [Backup](backup.md) and [Restore](restore.md)
requests across all namespaces to a Restic repository.
[Install Backup](README.md#install) once per cluster. Keep the repository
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

The specification is immutable. Both `url` and `credentialRef.name` are required.

| Field | Type | Meaning |
| --- | --- | --- |
| `url` | string | Restic S3 URL with an HTTPS endpoint, bucket and optional prefix. Maximum 2,048 characters. Omit user information, query parameters and fragments. |
| `credentialRef.name` | string | Name of a Chomage [Credential](../../resources/credentials.chomage.dev/credential.md), up to 253 characters. |
| `initialize` | boolean | Optional. Defaults to `false`. Allow the verification Job to initialize a missing repository. |

The [credential payload](README.md#credential-formats) must contain
`RESTIC_PASSWORD`, `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`.
The controller requests an owned Secret in `chomage-system` for the access
check and in each namespace that uses this repository. Requests use the
annotation `credentials.chomage.dev/repository`. Read the
[trust and permissions](README.md#trust-and-permissions) before sharing
a repository.
The Secret reconciler supplies `data.repository`.

## Initialization

The verification Job first runs `restic cat config`. An accessible repository
passes immediately. Only Restic exit code 10 (repository missing) permits
initialization, and only when `initialize: true`. The Job runs `restic init`
once and then checks access again before reporting `Ready=True`.
A password error, lock, network failure or permission error does not
authorize initialization. Backup and Restore Jobs never initialize repositories.

Use a dedicated prefix and credentials with write access when creating a
repository. The setting applies to future verification Jobs too, including
checks after credential rotation. If the original repository disappears,
a new empty repository could be created at that URL. Initialization cannot
recover missing snapshots.

## Verify access

Wait for the `Ready` condition before submitting work. If the wait times
out, inspect the condition's `reason` and `message`.

```sh
kubectl wait --for=condition=Ready backuprepositories.backup.chomage.dev/primary --timeout=2m
kubectl get backuprepositories.backup.chomage.dev primary -o yaml
```

The controller runs an internal Job to check access with `restic cat config`.
The repository exposes only the `Ready` condition. For example, a successful
check produces the following status.

```yaml
status:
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
| `Unknown` | `WaitingForCredential` | Check the Credential name and Secret reconciler if delivery stalls. |
| `Unknown` | `VerifyingAccess` | The controller is waiting for the access check to finish. |
| `True` | `RepositoryAccessible` | Restic opened the repository. |
| `False` | `CredentialConflict` | Check the requested Secret's owner and credential annotation. |
| `False` | `InvalidCredential` or `InvalidPassword` | Check the credential payload or the Restic password. |
| `False` | `InvalidRepository` or `RepositoryNotFound` | Verify the URL and confirm that the repository is initialized. |
| `False` | `InitializationFailed` | Check write permissions and inspect the prefix for existing repository data. |
| `False` | `RepositoryLocked` or `VerificationFailed` | Check repository locks, connectivity and access permissions. |

New Backup and Restore Jobs wait for `Ready=True` with `observedGeneration`
matching `metadata.generation`. A change to the requested Secret in
`chomage-system` triggers another check. `lastTransitionTime` changes only
when the condition switches between `True`, `False` and `Unknown`.

After fixing a failed check, rotate the credential or recreate the declaration
to retry. Deleting the resource removes its owned Secrets and check Jobs.
The external repository and its snapshots remain available.

[API definition](../../../applications/backup/chart/crds/backuprepositories.yaml)
