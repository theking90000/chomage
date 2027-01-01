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

`chomage.dev/v1` · Cluster scope · `machines`

| Field | Type | Contract |
| --- | --- | --- |
| `provisioning` | object | SSH settings for initial installation. Optional |
| `provisioning.ssh` | object | Required when `provisioning` is present |
| `provisioning.ssh.address` | string | Host address reachable by the workstation. Required for SSH · min length `1` · max length `253` |
| `provisioning.ssh.port` | integer | SSH port. Optional · default `22` · min `1` · max `65535` |
| `provisioning.ssh.user` | string | SSH account. Debian inspection accepts `root` or `debian` with noninteractive sudo. Optional · default `root` · min length `1` · max length `64` |
| `provisioning.ssh.key` | string | [Credential](../credentials.chomage.dev/credential.md) name for the SSH private key. The account must authorize its public key. Required for SSH · min length `1` · max length `253` |
| `provisioning.ssh.hostKey` | string | Pinned OpenSSH Ed25519 host public key without options or comments. Optional · min length `1` · max length `8192` |

## Access by phase

```text
TalosEnrollment
  +-- provisioning --> Machine.provisioning.ssh
  +-- management ----> Talos API over WireGuard
```

A Machine declaration alone initiates no connection. For installation, supply an SSH key usable without a separate passphrase. If the host key is unpinned, verify the presented fingerprint independently before approving the boot.

[API definition](../../../packages/machine/crds/machines.yaml)
