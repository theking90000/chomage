# Machine

A Machine gives an existing server a name. You can record the name before deciding what to install.

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: cedar
spec: {}
```

This declaration alone never contacts the server. A [TalosEnrollment](../talos.chomage.dev/talos-enrollment.md) tells Chomage which machine to manage.

## Optional SSH access

To let Chomage sign in remotely for an inspection, replace the empty `spec` above with your SSH connection details.

```yaml
spec:
  provisioning:
    ssh:
      address: 192.0.2.10
      key: cedar-ssh
```

| Field under `provisioning.ssh` | What to supply |
| --- | --- |
| `address` | The server address as seen from your computer. |
| `key` | The name of a [Credential](../credentials.chomage.dev/credential.md) containing the SSH private key. The key must be usable without a second password. |
| `port` | Optional SSH port. Defaults to `22`. |
| `user` | The SSH account to use. Defaults to `root`. |
| `hostKey` | Optional server public key in OpenSSH Ed25519 format, without a comment. Obtain it from a trusted source. |

The server's public key identifies the server. Your private key lets you sign in. If you omit `hostKey`, Chomage remembers the first key it sees only for this inspection and installation attempt. Verify the fingerprint independently before approving a boot.

[What you approve](../../guides/machines.md#what-you-approve) · [API definition](../../../packages/machine/crds/machines.yaml)
