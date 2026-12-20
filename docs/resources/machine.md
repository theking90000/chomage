# Machine

A Machine names a physical or virtual host. An installed host can use `spec: {}`. Optional fields constrain hardware discovery or provide an SSH target for Debian installation.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.hostname` | string | No | Linux hostname and Kubernetes Node name. Defaults to `metadata.name`. An override must be unique and follow the [resource naming rules](README.md#document-fields). |
| `spec.arch` | string | With identity | CPU architecture, `amd64` or `arm64`. Discovered when omitted. |
| `spec.firmware` | string | With identity | Boot firmware, `bios` on amd64 or `uefi` on either architecture. Discovered when omitted. First installation requires Secure Boot off. |
| `spec.identity` | object | No | Exact system, network interface and disk identity. Omission enables discovery. An empty or partial object is invalid. |
| `spec.provisioning` | object | No | SSH target and constraints for installing or replacing a Debian host. Omission disables SSH provisioning. |

The historical field `spec.role` is rejected. The role belongs to [ClusterMember](cluster-member.md).

### Hardware identity

All four fields are required when `spec.identity` is present. A mismatch stops the operation.

| Field | Type | Meaning |
| --- | --- | --- |
| `spec.identity.uuid` | string | Unique hardware system UUID in lowercase, hyphenated form. All-zero and all-`f` UUIDs are invalid. |
| `spec.identity.mac` | string | Unique, nonzero unicast MAC of the management interface, in lowercase colon-separated form. |
| `spec.identity.disk` | string | Whole system disk device path, such as `/dev/vda` or `/dev/nvme0n1`. |
| `spec.identity.bytes` | integer | Exact disk capacity in bytes, at least 2 GiB and divisible by 512. |

### Provisioning

Only `address` is required when the block is present. An installed Talos host remains manageable without this block.

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.provisioning.address` | string | Yes | Unique IPv4 address of the Debian host as reached from the bootstrap workstation. The address must be assigned to the host's physical interface. |
| `spec.provisioning.user` | string | No | SSH account, `debian` with passwordless sudo or `root`. Defaults to `debian`. |
| `spec.provisioning.port` | integer | No | SSH port from 1 to 65535. Defaults to `22`. |
| `spec.provisioning.hostKey` | string | No | Expected SSH server public key in `ssh-ed25519 <base64>` form. A mismatch stops installation. If omitted, bootstrap discovers the key and displays its SHA-256 fingerprint before disk approval. |
| `spec.provisioning.link` | string | No | Expected Debian interface name, up to 15 characters, excluding `lo`. Requires a hardware identity. |
| `spec.provisioning.adminIPv4` | string | No | Expected SSH client address as seen by Debian, expressed as an IPv4 `/32`. Requires a hardware identity. |

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: beacon
spec:
  provisioning:
    address: 192.0.2.10
```
