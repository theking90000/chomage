# BackupRepository CRD

A BackupRepository connects [Backup](backup.md) and [Restore](restore.md)
requests across all namespaces to an existing Restic repository.
[Install Backup](README.md#install) once per cluster. Initialize the repository separately
and keep its password and access keys available outside the cluster.

Run `chomage add backup` to [connect a repository](README.md#connect-a-repository).
On the first run, accept the repository setup prompt after chart selection.
Subsequent runs add a repository directly. You can paste a new credential
or reference an existing operator-shared Credential.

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

## Spec

Both fields are required and immutable. Neither has a default.

| Field | Type | Meaning |
| --- | --- | --- |
| `url` | string | Restic S3 URL with an HTTPS endpoint, bucket and optional prefix. Maximum 2,048 characters. Omit user information, query parameters and fragments. |
| `credentialRef.name` | string | Name of a Chomage [Credential](../../resources/credentials.chomage.dev/credential.md), up to 253 characters. |

The [credential payload](README.md#credential-formats) must contain
`RESTIC_PASSWORD`, `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`.
The controller requests an owned Secret in `chomage-system` for the access
check and in each namespace that uses this repository. Requests use the
annotation `credentials.chomage.dev/repository`. Read the
[trust and permissions](README.md#trust-and-permissions) before sharing
a repository.
The Secret reconciler supplies `data.repository`.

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
| `False` | `RepositoryLocked` or `VerificationFailed` | Check repository locks, connectivity and access permissions. |

New Backup and Restore Jobs wait for `Ready=True` with `observedGeneration`
matching `metadata.generation`. A change to the requested Secret in
`chomage-system` triggers another check. `lastTransitionTime` changes only
when the condition switches between `True`, `False` and `Unknown`.

After fixing a failed check, rotate the credential or recreate the declaration
to retry. Deleting the resource removes its owned Secrets and check Jobs.
The external repository and its snapshots remain available.

[API definition](../../../applications/backup/chart/crds/backuprepositories.yaml)
