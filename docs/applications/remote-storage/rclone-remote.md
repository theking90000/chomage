# RcloneRemote CRD

[Remote Storage](README.md) uses this [cluster-scoped resource](../../../applications/remote-storage/chart/crds/rcloneremotes.yaml)
to request a CSI Secret. Run `chomage add remote-storage` and create a new
remote. Choose an existing operator-shared Credential or encrypt the
complete rclone configuration in the same commit. For an existing Credential,
enter the section name directly. The wizard excludes known infrastructure
keys, including the operator identity. For other Credentials, verify that
the file contains your section and is shared with the operator. The CLI
cannot inspect encrypted contents or confirm recipients without decryption.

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

The operator populates
`configData` in Secret `rclone-<remote UID>` in `chomage-remote-storage`.
Ready means the file was delivered, the selected section has a type and
no conflicting section was detected. Provider access is tested at mount
time. For InvalidConfiguration check the section name and file format.
For WaitingForCredential check the name and operator sharing. For
CredentialConflict inspect Secret ownership and the
`credentials.chomage.dev/configData` annotation.

## Section names and collisions

Veloxpack loads every section of a file into a configuration shared by
mounts on a node. Use unique section names across Credentials, including
helper sections used by `crypt` or `alias`. Two remotes can select different
sections of the same Credential. For several classes using one section,
reference the same RcloneRemote from each class.

If two remotes select the same name or distinct files have overlapping
sections, both report `Ready=False` with reason `RemoteNameConflict`.
Check the other remote named in the condition. Stop affected workloads,
verify their data destinations and rename conflicting sections and any
references to them. Replace the declaration if its selected section changes.
The controller withdraws affected classes and republishes them after
resolution. Existing PVs and active mounts remain in place. Unmount old
consumers before reusing a section name for another provider. This check
covers only configurations managed by this controller.

## Rotation and removal

The spec is immutable. Rotate the contents of the same Credential and
remount consumers to pick up new bytes. During rotation, each remote
receives its own copy. If delivered copies differ, affected remotes report
`CredentialRotating` and their classes are withdrawn until the copies agree.
Existing mounts and PVs are unchanged.

If a Secret read fails, its remote reports `ObservationFailed`. The
controller pauses new publications and reports `InventoryIncomplete`
where it cannot rule out a collision. Existing classes stay in place
unless the controller can confirm their remote is absent, invalid or
replaced. Check the controller logs and Secret permissions.

Deleting the remote removes its
owned Secret. Recreating it gives a new UID and cannot restore the original
PV Secret references. Keep the original remote until its volumes are retired.

## RcloneRemote field reference

`storage.chomage.dev/v1` · Cluster scope · `rcloneremotes`

Paths below are relative to `spec`. Required fields inside optional objects apply when the object is present.

| Field | Type | Presence and constraints |
| --- | --- | --- |
| `credentialRef` | object | Required |
| `credentialRef.name` | string | Required · min length `1` · max length `253` · pattern `^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` |
| `remote` | string | Required · max length `128` · pattern `^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$` |

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `conditions` | object[] | — |
| `conditions[].type` | string | `Ready` |
| `conditions[].status` | string | `True`, `False`, `Unknown` |
| `conditions[].reason` | string | — |
| `conditions[].message` | string | — |
| `conditions[].observedGeneration` | integer | format `int64` |
| `conditions[].lastTransitionTime` | string | format `date-time` |
