# Key

A Key holds one encrypted credential. Its `metadata.name` identifies the credential's role or serves as the name referenced by a registry or network member.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.type` | string | Yes | Kind of credential inside the encrypted file. The supported types appear below. |
| `spec.encrypted` | string | Yes | Standard base64 encoding of a binary age file, on one line. The decoded file can be at most 4 MiB. |

## Credential types

| `spec.type` | Credential | Decrypted by |
| --- | --- | --- |
| `age` | `master`, the instance's root identity | Master password |
| `age` | `operator`, the in-cluster identity | Master identity |
| `ssh` | `machine` for Debian login or `git-bootstrap` for CLI edits | Master identity |
| `ssh` | `git-reader` for repository reads | Master or operator identity |
| `ssh` | `git-writer` for editor publication, projected by bootstrap | Master identity |
| `known-hosts` | `git-host`, the Git server's pinned Ed25519 host key | Master identity |
| `registry` | Pull credential for one registry host | Master or operator identity |
| `wireguard` | `recovery-wireguard`, the workstation recovery key | Master identity |
| `wireguard` | Private key dedicated to one network member | Master or operator identity |
| `talos` | One [Talos credential](../../infrastructure/bootstrap/talosconfig/keys.go), such as a token or a CA certificate and signing key | Master identity |

Any collection containing Keys requires at least `master`, `operator` and `machine`. Validation checks the ciphertext format. [Recovery checks](../recovery.md) also verify the decrypted credentials and recipients.

## Example

The ciphertext is abbreviated and cannot be used for recovery.

```yaml
apiVersion: chomage.dev/v1
kind: Key
metadata:
  name: master
spec:
  type: age
  encrypted: YWdlLWVuY3J5cHRpb24ub3JnL3Yx...
```
