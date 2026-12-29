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

## What can change?

The distribution on your computer tries to reach Talos through the [Cluster](../chomage.dev/cluster.md)'s management connection. On a matching installation it can add peers and update supported settings without a reboot.

If Talos does not answer and you supplied SSH access, Chomage can ask to inspect the machine. **Installing Talos erases the system disk and requires your approval.** A certificate mismatch stops the connection. Chomage does not try to reinstall the server to resolve that mismatch.

[Check your server](../../guides/machines.md) · [API definition](../../../packages/talosenrollment/crds/talosenrollments.yaml)
