# Machine

A Machine identifies a physical or virtual host by name and initial SSH address. Optional constraints bind the declaration to specific hardware. A Machine alone grants no permission to install or erase a disk.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.address` | string | Yes | Unique unicast IP for initial SSH access, without a port. Debian enrollment requires a directly reachable IPv4 address. |
| `spec.hostname` | string | No | Unique node hostname following the [resource naming rules](README.md#document-fields). Defaults to `metadata.name` during discovery. |
| `spec.arch` | string | With identity | CPU architecture, `amd64` or `arm64`. Discovered when omitted. |
| `spec.firmware` | string | With identity | Boot firmware, `bios` on amd64 or `uefi` on either architecture. Discovered when omitted. First installation requires Secure Boot off. |
| `spec.identity` | object | No | Exact system, network interface and disk identity. Omission enables discovery. An empty or partial object is invalid. |
| `spec.provisioning` | object | For pinned Debian installation | SSH and network settings for the Debian handoff. |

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

During discovery, `user`, `port` and `hostKey` are optional. With a fixed hardware identity, a provisioning block requires every field except `port`. Installing Debian hosts with a fixed identity also requires an explicit hostname.

| Field | Type | Meaning |
| --- | --- | --- |
| `spec.provisioning.user` | string | SSH account, `debian` with passwordless sudo or `root`. Defaults to `debian` during discovery. |
| `spec.provisioning.port` | integer | SSH port from 1 to 65535. Defaults to `22`. |
| `spec.provisioning.hostKey` | string | Expected server public key in `ssh-ed25519 <base64>` form, without a comment. A fingerprint or login key is invalid here. |
| `spec.provisioning.link` | string | Debian management interface name, up to 15 characters, excluding `lo`. Requires a hardware identity. |
| `spec.provisioning.adminIPv4` | string | SSH client's source address as seen by Debian, expressed as an IPv4 `/32`. Requires a hardware identity. |

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Machine
metadata:
  name: beacon
spec:
  address: 192.0.2.10
```
