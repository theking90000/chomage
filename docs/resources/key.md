# Key

A Key holds one encrypted credential. Keeping the Keys in your private repository lets you [recover access](../recovery.md) to your infrastructure from another workstation.

When you run `chomage init`, the CLI creates a master identity and protects it with your master password. The master identity can decrypt every other Key in the repository. The operator identity can decrypt a subset of those Keys.

The CLI creates additional Keys when you add a [WireGuard peer](network-member.md) or supply a [Registry](registry.md) login. Reconciliation uses the existing credentials and never generates replacements.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Key
metadata:
  name: master
spec:
  type: age
  encrypted: YWdlLWVuY3J5cHRpb24ub3JnL3Yx...
```

The example abbreviates the encrypted value. Use `chomage recovery check` to verify your credentials offline.

## Spec

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `type` | string | Yes | Type of credential. |
| `encrypted` | string | Yes | A binary age file encoded as a single line of base64. |

## Credential types

| `spec.type` | Credential | Decrypted by |
| --- | --- | --- |
| `age` | `master`, the instance’s root identity | Master password |
| `age` | `operator`, the in-cluster identity | Master identity |
| `ssh` | `machine` for Debian login or `git-bootstrap` for CLI edits | Master identity |
| `ssh` | `git-reader` for repository reads | Master or operator identity |
| `ssh` | `git-writer` for the editor to publish changes | Master identity |
| `known-hosts` | `git-host`, the Git server’s pinned Ed25519 host key | Master identity |
| `registry` | Pull credential for one registry host | Master or operator identity |
| `wireguard` | `recovery-wireguard`, the workstation recovery key | Master identity |
| `wireguard` | Private key dedicated to one network member | Master or operator identity |
| `talos` | One [Talos credential](../../infrastructure/bootstrap/talosconfig/keys.go), such as a token or a CA certificate and signing key | Master identity |
