# Key

A Key holds one encrypted credential. Chomage stores Keys alongside the resources that use them. With a trusted copy of your repository and your master password, you can [recover access](../../cli/recovery-check.md) to your infrastructure from another workstation.

When you run [`chomage init`](../../cli/init.md), the CLI creates a master identity and protects it with your password. That identity can decrypt every other Key in the repository.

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

The encrypted value is abbreviated. Use [`chomage recovery check`](../../cli/recovery-check.md) to verify your credentials offline.

## [Spec](../../../applications/core/crds/keys.yaml)

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `type` | string | Yes | Type of credential. |
| `encrypted` | string | Yes | A binary age file encoded as a single line of base64. |

## Credential types

The CLI creates additional Keys when you add a [WireGuard peer](../networking/network-member.md) or supply a [Registry](registry.md) login. Reconciliation reuses these credentials.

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
| `talos` | One [Talos credential](../../../infrastructure/bootstrap/talosconfig/keys.go), such as a token or a CA certificate and signing key | Master identity |
| `opaque` | Binary credential supplied by the administrator | Master identity |

## Opaque credentials

Use an opaque Key for a credential whose format the Application understands. Keep the source file outside the repository. Run this command from the instance checkout.

```sh
chomage create key < /private/credential
```

Enter a name such as `opaque-publisher` at the terminal. The name must be a DNS label starting with `opaque-`, up to 63 characters in total. The CLI reads 1 to 65,536 bytes from standard input, including zero bytes and any trailing newlines. A pipe also works. Keep the credential out of command arguments and shell history.

Review the [combined Git diff](../../cli/create.md) before approving publication. The new `Key` has `spec.type: opaque` and an encrypted value bound to the Key name, Cluster name and repository. Only the master identity can decrypt it. A reference grants no access to the bytes. This command creates no runtime Secret.

To rotate, repeat the command with new bytes and the same name. Confirm the rotation and review the diff. Identical bytes leave the ciphertext unchanged. Reconciliation never rotates a Key. To retire an unused credential, remove the declaration from Git. Old ciphertext remains in history, so revoke unused credentials at the provider.
