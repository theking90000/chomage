# TalosEnrollment

TalosEnrollment binds one [Machine](../chomage.dev/machine.md) to a Talos role and a WireGuard member. It declares the installation and ongoing configuration that the enrollment agent reconciles on that host.

```yaml
apiVersion: talos.chomage.dev/v1
kind: TalosEnrollment
metadata:
  name: cedar-control
spec:
  machine: cedar
  configuration: control
  network:
    member: cedar
```

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `machine` | `string` | Required. Machine name. Selects the provisioning target and installed hostname. |
| `configuration` | `string` | Required. [TalosConfiguration](talos-configuration.md) name. Selects the cluster, role and components. |
| `network.member` | `string` | Required. [NetworkMember](../networking.chomage.dev/network-member.md) name. Selects the host's WireGuard address, key and peers. |

## Exclusive claims

```text
TalosEnrollment/cedar-control
  +--> Machine/cedar
  +--> TalosConfiguration/control
  +--> NetworkMember/cedar
```

Each Machine and NetworkMember can belong to only one enrollment. Competing claims block the affected enrollments. A TalosConfiguration can be shared.

The selected member must be distinct from [Cluster.spec.accessFrom](../chomage.dev/cluster.md) and on the same network.

## Installation

Supply SSH access through the Machine for initial provisioning. **Installing Talos permanently erases the system disk and requires explicit approval.** The agent manages the installed system through the Talos API over WireGuard.

[API definition](../../../packages/talosenrollment/crds/talosenrollments.yaml)
