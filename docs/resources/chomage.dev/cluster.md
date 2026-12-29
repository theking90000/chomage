# Cluster

A Cluster gives a group of Talos machines a shared identity. It also names the private connection you use to manage them.

```yaml
apiVersion: chomage.dev/v1
kind: Cluster
metadata:
  name: grove
spec:
  accessFrom: desk
  id: "<Talos cluster ID>"
  secret: grove-secret
  trustdToken: grove-trust
  talosCA: grove-talos
```

`grove` is the name you choose. Replace the example `id` with the actual identifier from your Talos secrets bundle, the collection of keys and tokens for this cluster.

| Field | What to supply |
| --- | --- |
| `accessFrom` | A [NetworkMember](../networking.chomage.dev/network-member.md) reserved for management. It must share the machines' network and cannot be assigned to an enrolled machine. |
| `id` | The value of `cluster.id` in the bundle. |
| `secret` | Name of the [Credential](../credentials.chomage.dev/credential.md) holding the text of `cluster.secret`. |
| `trustdToken` | Name of the Credential holding the text of `trustdinfo.token`. |
| `talosCA` | Name of the Credential holding `certs.os` with its `crt` and `key` fields. |

Keep these values together for recovery. Changing the ID or generating fresh secrets gives you a different identity.

Machines join through a [TalosConfiguration](../talos.chomage.dev/talos-configuration.md) that names this Cluster and a [TalosEnrollment](../talos.chomage.dev/talos-enrollment.md) that selects that configuration.

[Running services](../../guides/cluster.md) · [API definition](../../../packages/talos/crds/clusters.yaml)
