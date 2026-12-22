# Machine

A Machine represents a host in your infrastructure. You can connect it to several [Networks](network.md) and make it a member of your [Cluster](cluster.md).

When you enroll a machine in the cluster, the Chomage CLI discovers its hardware. If you’re [installing Talos Linux](../../infrastructure/bootstrap/installation/README.md) on a Debian host, the CLI connects over SSH and asks for your approval before erasing the system disk.

## Example

The name `beacon` identifies the same machine in its [network membership](network-member.md#example) and its [cluster membership](cluster-member.md#example).

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: beacon
spec:
  provisioning:
    address: 192.0.2.10
```

Once Talos is installed, you can omit `provisioning`. If you have no other settings to specify, use `spec: {}`.

## [Spec](../../applications/chomage/crds/machines.yaml)

All fields are optional. If you specify hardware details, the CLI checks them against the machine it discovers.

| Field | Type | Description |
| --- | --- | --- |
| `hostname` | string | Hostname and Kubernetes node name. Defaults to `metadata.name` and must be unique. |
| `provisioning` | object | SSH connection to the Debian host. |
| `arch` | string | CPU architecture, `amd64` or `arm64`. |
| `firmware` | string | Boot firmware. Both architectures support `uefi`. Only amd64 supports `bios`. |
| `identity` | object | Expected hardware identity. |

### Provisioning

Only `address` is required when you specify `provisioning`.

| Field | Type | Description |
| --- | --- | --- |
| `address` | string | IPv4 address of the Debian host’s SSH interface. |
| `user` | string | `debian` with passwordless sudo (default) or `root`. |
| `port` | integer | SSH port. Defaults to `22`. |
| `hostKey` | string | Expected SSH host key in `ssh-ed25519 <base64>` form. If omitted, verify the displayed fingerprint independently before approving installation. |
| `link` | string | Expected interface name on Debian. Requires `identity`. |
| `adminIPv4` | string | Expected SSH client address as seen by Debian, expressed as an IPv4 `/32`. Requires `identity`. |

### Hardware identity

If you specify `identity`, include `arch`, `firmware` and all four fields below. A mismatch stops installation.

| Field | Type | Description |
| --- | --- | --- |
| `uuid` | string | System UUID in lowercase, hyphenated form. |
| `mac` | string | MAC address of the management interface in lowercase, colon-separated form. |
| `disk` | string | Whole system disk, such as `/dev/vda` or `/dev/nvme0n1`. |
| `bytes` | integer | Exact disk capacity in bytes. |
