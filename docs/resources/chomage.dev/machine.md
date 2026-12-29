# Machine

A Machine identifies a physical or virtual server. To install Talos on a machine running Debian, Chomage needs SSH access. SSH lets Chomage sign in to the server remotely.

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: cedar
spec:
  provisioning:
    ssh:
      address: 192.0.2.10
      user: root
      key: cedar-ssh
```

The server must already accept the public key that goes with the private key in [Credential](../credentials.chomage.dev/credential.md) `cedar-ssh`. The chosen account needs permission to inspect the machine and prepare the installation.

```text
Machine "cedar"
  |
  +--> address   192.0.2.10
  +--> user      root
  +--> key       Credential "cedar-ssh"
```

| Field under `provisioning.ssh` | What to supply |
| --- | --- |
| `address` | The server address as seen from your computer. |
| `key` | The name of a [Credential](../credentials.chomage.dev/credential.md) containing the SSH private key. The key must be usable without a second password. |
| `port` | SSH port. Defaults to `22`. |
| `user` | The SSH account to use. Defaults to `root`. |
| `hostKey` | Server public key in OpenSSH Ed25519 format, without a comment. Obtain it from a trusted source. |

The public key identifies the server. Verify it independently before granting access. The private key lets Chomage sign in.

## Installation and ongoing access

A [TalosEnrollment](../talos.chomage.dev/talos-enrollment.md) connects this machine to its role and private network. Declaring a Machine alone leaves the server untouched.

Once Talos is installed and reachable through the cluster's private network, Chomage uses the Talos API to manage it.

[API definition](../../../packages/machine/crds/machines.yaml)
