# BackupRepository CRD

A BackupRepository connects [Backup](backup.md) and [Restore](restore.md)
requests across all namespaces to an existing Restic repository.
[Install Backup](README.md#install) once per cluster. Initialize the repository separately
and keep its password and access keys available outside the cluster.

```yaml
apiVersion: backup.chomage.dev/v1
kind: BackupRepository
metadata:
  name: primary
spec:
  url: s3:https://s3.example.org/bucket/photos
  credentialRef:
    name: photos-repository
```

## Spec

Both fields are required and immutable. Neither has a default.

| Field | Type | Meaning |
| --- | --- | --- |
| `url` | string | Restic S3 URL with an HTTPS endpoint, bucket and optional prefix. Maximum 2,048 characters. Omit user information, query parameters and fragments. |
| `credentialRef.name` | string | Name of a Chomage [Credential](../../resources/credentials.chomage.dev/credential.md), up to 253 characters. |

The [credential payload](README.md#connect-a-repository) must contain
`RESTIC_PASSWORD`, `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`.
The controller requests an owned Secret in `chomage-system` for the access
check and in each namespace that uses this repository. Requests use the
annotation `credentials.chomage.dev/repository`. Read the
[trust and permissions](README.md#trust-and-permissions) before sharing
a repository.
The Secret reconciler supplies `data.repository`.

## Verify access

```sh
kubectl get backuprepositories.backup.chomage.dev primary -o yaml
```

Check `status.phase` and `status.reason` before submitting work.

| Phase | What to check |
| --- | --- |
| `Pending` | For `WaitingForCredential`, check the Credential name and Secret reconciler. For `CredentialConflict`, check Secret ownership and the request annotation. |
| `Running` | The worker is checking repository access with `restic cat config`. |
| `Ready` | The last check succeeded. The controller checks again when the Secret version changes. |
| `Failed` | Check the URL, payload and password. Inspect the [Job details](README.md#read-the-result) for warnings and exit codes. |

After fixing a failed check, rotate the credential or recreate the declaration
to retry. Deleting the resource removes its owned Secrets and check Jobs.
The external repository and its snapshots remain available.

[API definition](../../../applications/backup/chart/crds/backuprepositories.yaml)
