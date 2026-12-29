# EtcdConfiguration

Kubernetes stores the state of the cluster in etcd. This resource tells the control planes which signing key to use so their etcd members can recognize one another.

```yaml
apiVersion: etcd.chomage.dev/v1
kind: EtcdConfiguration
metadata:
  name: grove-store
spec:
  ca: grove-etcd
```

| Field | What to supply |
| --- | --- |
| `ca` | Name of a [Credential](../credentials.chomage.dev/credential.md) holding the `certs.etcd` part of the Talos secrets bundle. Keep the certificate (`crt`) and signing key (`key`) together. |

Use the same EtcdConfiguration for all etcd members of one cluster. Use a separate certificate authority for etcd, distinct from the ones used by Talos and Kubernetes.

Select this resource in a control plane's [TalosConfiguration](../talos.chomage.dev/talos-configuration.md). A worker cannot select it.

Chomage checks the declared members before starting a new etcd cluster. An existing cluster that has lost contact with a member needs investigation. Deleting a declaration does not remove a voting member or restore its data.

[Access and backups](../../guides/access.md) · [API definition](../../../packages/etcd/crds/etcdconfigurations.yaml)
