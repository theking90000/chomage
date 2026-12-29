# TalosEnrollment

An enrollment tells Chomage to manage a specific server. It brings together the machine, its role and its private connection.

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

| Field | What to supply |
| --- | --- |
| `machine` | The [Machine](../chomage.dev/machine.md) to manage. Its name becomes the hostname on installation. |
| `configuration` | The [TalosConfiguration](talos-configuration.md) that selects the cluster and role. |
| `network.member` | The [NetworkMember](../networking.chomage.dev/network-member.md) whose address and key belong on the server. |

In the example, the Machine and NetworkMember happen to have the same name. The fields link them. Each can belong to only one enrollment. Several machines can share `control`.

## Installation

```text
TalosEnrollment "cedar-control"
  +--> Machine "cedar"
  +--> NetworkMember "cedar"
  +--> TalosConfiguration "control"
```

For a new installation, supply [SSH access](../chomage.dev/machine.md) on the Machine. After installation, Chomage checks the server through the [Cluster](../chomage.dev/cluster.md)'s management connection. It can apply supported settings to an existing installation.

**Installing Talos permanently erases the system disk.** Back up your files and verify the machine and disk before approving installation. Permission to inspect the machine is separate from permission to erase it.

[API definition](../../../packages/talosenrollment/crds/talosenrollments.yaml)
