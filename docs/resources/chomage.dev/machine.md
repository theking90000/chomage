# Machine

Machine identifies an existing host and defines the SSH access [TalosEnrollment](../talos.chomage.dev/talos-enrollment.md) uses to provision it. The Machine name becomes the Talos hostname on installation.

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: node01
spec:
  provisioning:
    ssh:
      address: 192.0.2.10
      user: root
      key: node01-ssh
```

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `provisioning.ssh.address` | `string` | Required for SSH provisioning. Host address reachable by the enrolling agent. |
| `provisioning.ssh.key` | `string` | Required for SSH provisioning. [Credential](../credentials.chomage.dev/credential.md) name for the SSH private key. The account must authorize its public key. |
| `provisioning.ssh.port` | `integer` | SSH port, 1–65535. Defaults to `22`. |
| `provisioning.ssh.user` | `string` | SSH account. Defaults to `root`. |
| `provisioning.ssh.hostKey` | `string` | Pinned OpenSSH Ed25519 host public key without options or comments. |

## Access by phase

```text
TalosEnrollment
  +-- provisioning --> Machine.provisioning.ssh
  +-- management ----> Talos API over WireGuard
```

A Machine declaration alone initiates no connection. For installation, supply an SSH key usable without a separate passphrase. If the host key is unpinned, verify the presented fingerprint independently before approving the boot.

[API definition](../../../packages/machine/crds/machines.yaml)
