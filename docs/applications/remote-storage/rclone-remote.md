# RcloneRemote CRD

[Remote Storage](README.md) uses this [cluster-scoped resource](../../../applications/remote-storage/chart/crds/rcloneremotes.yaml)
to request a CSI Secret. Run `chomage add remote-storage` and create a new
remote. Choose an existing operator-shared Credential or encrypt the
complete rclone configuration in the same commit. For an existing Credential,
enter the section name directly. The wizard leaves its contents encrypted.

```yaml
apiVersion: storage.chomage.dev/v1
kind: RcloneRemote
metadata:
  name: cloud
spec:
  credentialRef:
    name: cloud-config
  remote: store
```

Both fields are required. The Credential must be shared with the operator.
Use the section name without brackets or a trailing colon. Names start
with a letter, digit or underscore and may also contain dots and hyphens
(up to 128 characters). For example, a file with a section named `[store]`
can provide S3 configuration. Supply the original INI bytes, without an
rclone configuration password or a surrounding JSON object.

Run `kubectl describe rcloneremote cloud`. The operator populates
`configData` in Secret `rclone-<remote UID>` in `chomage-remote-storage`.
Ready confirms delivery only. The driver parses the file at mount time.
For WaitingForCredential check the name and operator sharing. For
CredentialConflict inspect Secret ownership and the
`credentials.chomage.dev/configData` annotation.

The spec is immutable. Rotate the contents of the same Credential and
remount consumers to pick up new bytes. Deleting the remote removes its
owned Secret. Recreating it gives a new UID and cannot restore the original
PV Secret references. Keep the original remote until its volumes are retired.
