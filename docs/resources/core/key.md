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
| `deliverTo` | string | No | Request [delivery](#delivery-to-an-application) to one isolated Application. Only available for opaque Keys. |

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

## Delivery to an Application

An opaque Key stays in encrypted storage unless you request delivery and approve it at the terminal. Use a compatible package with a digest pin and `spec.namespace: isolated`. The package must identify a [dedicated consumer image](../../../integrations/flux/delivery/credentials.md). The standard Application workload and its Helm installer receive no access to this credential.

After creating the Key, add `deliverTo` to its existing spec. Keep the complete ciphertext. This example abbreviates it.

```yaml
apiVersion: chomage.dev/v1
kind: Key
metadata:
  name: opaque-publisher
spec:
  type: opaque
  encrypted: YWdlLWVuY3J5cHRpb24ub3JnL3Yx...
  deliverTo: publisher
```

A Key can select one Application and an Application can receive one Key. Commit the change to your private checkout and publish it to `main`. Run `chomage --plan` to inspect the proposed delivery. Run `chomage` to review the Key name and ciphertext revision, Application UID, chart path and digest, release specification hash, image digest and target Pod. A change to Git alone cannot approve delivery.

Bootstrap places the plaintext in an immutable Kubernetes Secret in a restricted namespace dedicated to this Key. A single Pod called `consumer` receives the file. **Only approve an image you trust with the credential.** The image can copy or send the bytes elsewhere. Confirm that you trust the cluster, Secret admission webhooks and administrators before approving.

Run `chomage --plan --json` and inspect `delivery.credentials`. Each entry identifies the binding, revision, namespace and readiness. After the namespace exists, a separate observer can use [KubernetesAccess](kubernetes-access.md) with the core API group, resource `pods` and verb `get` in that namespace. Namespaced grants here are limited to reading Pods. Log access and workload changes are excluded. The observer can read the Pod's `chomage.dev/credential-binding` annotation and Ready condition without reading the Secret.

### Rotation, withdrawal and recovery

- **Rotate** with `chomage create key` using the existing name. Keep the old credential valid while the replacement starts. Run `chomage` and review the new revision. Expect downtime while the old Pod exits. Rerun after termination and again after the new consumer becomes ready. Bootstrap retains the old Secret until the replacement confirms consumption. Verify the provider operation separately, then revoke the old credential at its source.
- **Withdraw** by removing `deliverTo` or the whole opaque Key from Git. Remove the reference in the same edit if you remove the Application. Run `chomage` until the Pod is gone and the obsolete Secrets are removed. The empty namespace remains. Deleting a Secret cannot revoke copies. Revoke the credential at the provider, immediately if you suspect exposure.
- **Recover** with the trusted checkout and master password. Run `chomage recovery check`, inspect `chomage --plan` and rerun `chomage`. Bootstrap requires fresh approval to restore a missing projection, release a scheduling gate or deliver to a replacement Application. If an old node is unreachable or a Pod was forcibly deleted, fence that node or revoke its credential before allowing a replacement. A lost API object cannot prove the old process has stopped.

The kubelet can restart a container in the existing Pod. Creating another Pod, rotating, changing the approved package or withdrawing access requires bootstrap. An unavailable dependency can delay delivery. Inspect the reported blocker before retrying.
